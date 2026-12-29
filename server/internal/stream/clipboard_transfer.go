package stream

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	ClipboardFilesClearType = "clipboard.files.clear"
	clipboardFilesChunk     = "clipboard.files.chunk"
	clipboardFilesFinish    = "clipboard.files.finish"
	clipboardFilesCancel    = "clipboard.files.cancel"
	clipboardPullTimeout    = 3 * time.Minute
	clipboardBytesPerSecond = 8 << 20
	maxClipboardPacketBytes = FileChunkBytes*2 + 8192
)

var errClipboardTransfer = errors.New("clipboard file transfer failed or was canceled")

// ClipboardLink has one independent send and receive selection per connection.
// The platform requests the selected files at paste time through Pull.
type ClipboardLink struct {
	mu         sync.Mutex
	ctx        context.Context
	cancel     context.CancelFunc
	send       func(context.Context, []byte) bool
	onOffer    func(ClipboardFileOffer)
	onProgress func(int64, int64)
	local      *ClipboardFiles
	remote     ClipboardFileOffer
	expires    time.Time
	in         *clipboardIncoming
	cancelOut  context.CancelFunc
	outID      string
	cache      *clipboardIncoming
	cacheTimer *time.Timer
}

type clipboardIncoming struct {
	offer     ClipboardFileOffer
	dir       string
	done      chan struct{}
	err       error
	paths     []string
	index     int
	received  int64
	total     int64
	file      *os.File
	digest    hash.Hash
	keepUntil time.Time // paths already handed to an app may still be in use
}

func (in *clipboardIncoming) openFile(entry ClipboardFile) error {
	dir := filepath.Join(in.dir, entry.ID)
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, entry.Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	in.file, in.digest = file, sha256.New()
	return nil
}

type clipboardPiece struct {
	Type   string `json:"type"`
	Offer  string `json:"offer_id"`
	File   string `json:"file_id,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	Data   string `json:"data,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

var reapClipboardStagingOnce sync.Once

func reapClipboardStaging() {
	base := os.TempDir()
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	deadline := time.Now().Add(-24 * time.Hour)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, "xdesk-clipboard-") {
			continue
		}
		suffix := strings.TrimPrefix(name, "xdesk-clipboard-")
		// Only names issued by os.MkdirTemp or newClipboardID belong to us.
		if _, err := hex.DecodeString(suffix); (len(suffix) != 32 || err != nil) &&
			(len(suffix) == 0 || strings.Trim(suffix, "0123456789") != "") {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(deadline) {
			_ = os.RemoveAll(filepath.Join(base, name))
		}
	}
}

func NewClipboardLink(parent context.Context, send func(context.Context, []byte) bool, onOffer func(ClipboardFileOffer), onProgress func(int64, int64)) *ClipboardLink {
	reapClipboardStagingOnce.Do(func() { go reapClipboardStaging() })
	ctx, cancel := context.WithCancel(parent)
	link := &ClipboardLink{ctx: ctx, cancel: cancel, send: send, onOffer: onOffer, onProgress: onProgress}
	context.AfterFunc(ctx, link.Close)
	return link
}

func (l *ClipboardLink) push(ctx context.Context, packet any) bool {
	data, err := json.Marshal(packet)
	return err == nil && ctx.Err() == nil && l.send(ctx, data)
}

// Publish registers local clipboard files without reading their contents.
func (l *ClipboardLink) Publish(paths []string) bool {
	var selection *ClipboardFiles
	var offer ClipboardFileOffer
	if len(paths) != 0 {
		var err error
		selection, offer, err = NewClipboardFiles(paths)
		if err != nil {
			return false
		}
	}
	l.mu.Lock()
	if l.ctx.Err() != nil {
		l.mu.Unlock()
		if selection != nil {
			selection.Close()
		}
		return false
	}
	previous := l.local
	l.local = selection
	if l.cancelOut != nil {
		l.cancelOut()
	}
	l.mu.Unlock()
	if previous != nil {
		previous.Close()
	}
	if selection != nil {
		return l.push(l.ctx, offer)
	}
	return previous == nil || l.push(l.ctx, clipboardPiece{Type: ClipboardFilesClearType})
}

// Pull blocks only the paste callback. Transport callbacks keep reading packets.
func (l *ClipboardLink) Pull(ctx context.Context, id string) ([]string, error) {
	l.mu.Lock()
	if id == "" || ctx.Err() != nil || l.ctx.Err() != nil ||
		l.remote.ID != id || len(l.remote.Files) == 0 || !time.Now().Before(l.expires) {
		l.mu.Unlock()
		return nil, errClipboardTransfer
	}
	if l.cache != nil && l.cache.offer.ID == id {
		paths := l.deliverPathsLocked(l.cache)
		l.mu.Unlock()
		return paths, nil
	}
	if in := l.in; in != nil {
		l.mu.Unlock()
		return l.waitPull(ctx, in, false)
	}
	dir, err := newClipboardStagingDir()
	if err != nil {
		l.mu.Unlock()
		return nil, err
	}
	in := &clipboardIncoming{offer: l.remote, dir: dir, done: make(chan struct{})}
	l.in = in
	l.mu.Unlock()
	request := ClipboardFileRequest{Type: ClipboardFilesRequestType, ID: id, IDs: make([]string, 0, len(in.offer.Files))}
	for _, entry := range in.offer.Files {
		request.IDs = append(request.IDs, entry.ID)
	}
	if !l.push(ctx, request) {
		l.abortPull(in)
		return nil, errClipboardTransfer
	}
	return l.waitPull(ctx, in, true)
}

func (l *ClipboardLink) waitPull(ctx context.Context, in *clipboardIncoming, owner bool) ([]string, error) {
	timer := time.NewTimer(clipboardPullTimeout)
	defer timer.Stop()
	select {
	case <-in.done:
		l.mu.Lock()
		defer l.mu.Unlock()
		if in.err != nil {
			return nil, in.err
		}
		if l.cache != in || ctx.Err() != nil || l.ctx.Err() != nil {
			return nil, errClipboardTransfer
		}
		return l.deliverPathsLocked(in), nil
	case <-l.ctx.Done():
	case <-ctx.Done():
	case <-timer.C:
	}
	if owner && l.abortPull(in) {
		l.push(l.ctx, clipboardPiece{Type: clipboardFilesCancel, Offer: in.offer.ID})
	}
	return nil, errClipboardTransfer
}

func (l *ClipboardLink) abortPull(in *clipboardIncoming) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.in != in {
		return false
	}
	l.finishPull(errClipboardTransfer)
	return true
}

func (l *ClipboardLink) finishPull(err error) {
	in := l.in
	if in.file != nil {
		in.file.Close()
	}
	in.err = err
	l.in = nil
	if err != nil {
		in.paths = nil
		_ = os.RemoveAll(in.dir)
	} else {
		l.dropCacheLocked()
		l.cache = in
		l.cacheTimer = time.AfterFunc(clipboardOfferLifetime, func() { l.expireCache(in) })
	}
	close(in.done)
}

func (l *ClipboardLink) deliverPathsLocked(in *clipboardIncoming) []string {
	in.keepUntil = time.Now().Add(clipboardOfferLifetime)
	return append([]string(nil), in.paths...)
}

func (l *ClipboardLink) dropCacheLocked() {
	if l.cacheTimer != nil {
		l.cacheTimer.Stop()
		l.cacheTimer = nil
	}
	in := l.cache
	l.cache = nil
	if in == nil {
		return
	}
	if delay := time.Until(in.keepUntil); delay > 0 {
		// Native file managers read the returned paths after the paste callback.
		dir := in.dir
		time.AfterFunc(delay, func() { _ = os.RemoveAll(dir) })
	} else {
		_ = os.RemoveAll(in.dir)
	}
}

func (l *ClipboardLink) expireCache(in *clipboardIncoming) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cache == in {
		l.dropCacheLocked()
	}
}

func (l *ClipboardLink) Handle(kind string, raw []byte) bool {
	if !strings.HasPrefix(kind, "clipboard.files.") {
		return false
	}
	if l.ctx.Err() != nil || len(raw) > maxClipboardPacketBytes {
		return true
	}
	switch kind {
	case ClipboardFilesOfferType, ClipboardFilesClearType:
		var offer ClipboardFileOffer
		if kind == ClipboardFilesOfferType && (json.Unmarshal(raw, &offer) != nil || !offer.Valid()) {
			return true
		}
		l.mu.Lock()
		if l.ctx.Err() != nil {
			l.mu.Unlock()
			return true
		}
		if l.in != nil {
			l.finishPull(errClipboardTransfer)
		}
		l.dropCacheLocked()
		l.remote, l.expires = offer, time.Time{}
		if offer.ID != "" {
			l.expires = time.Now().Add(clipboardOfferLifetime)
		}
		l.mu.Unlock()
		if l.onOffer != nil {
			l.onOffer(offer)
		}
	case ClipboardFilesRequestType:
		var req ClipboardFileRequest
		if json.Unmarshal(raw, &req) == nil && clipboardID.MatchString(req.ID) {
			l.beginSend(req)
		}
	case clipboardFilesChunk, clipboardFilesFinish, clipboardFilesCancel:
		var piece clipboardPiece
		if json.Unmarshal(raw, &piece) == nil {
			l.receive(piece)
		}
	}
	return true
}

func (l *ClipboardLink) beginSend(req ClipboardFileRequest) {
	l.mu.Lock()
	selection := l.local
	if selection == nil || l.cancelOut != nil || req.ID != selection.offer.ID {
		l.mu.Unlock()
		l.push(l.ctx, clipboardPiece{Type: clipboardFilesCancel, Offer: req.ID})
		return
	}
	// All paths must be present before the destination is put on its clipboard.
	if len(req.IDs) != len(selection.offer.Files) {
		l.mu.Unlock()
		l.push(l.ctx, clipboardPiece{Type: clipboardFilesCancel, Offer: req.ID})
		return
	}
	for index, entry := range selection.offer.Files {
		if entry.ID != req.IDs[index] {
			l.mu.Unlock()
			l.push(l.ctx, clipboardPiece{Type: clipboardFilesCancel, Offer: req.ID})
			return
		}
	}
	readers, err := selection.Take(req, true)
	if err != nil {
		l.mu.Unlock()
		l.push(l.ctx, clipboardPiece{Type: clipboardFilesCancel, Offer: req.ID})
		return
	}
	ctx, cancel := context.WithTimeout(l.ctx, clipboardPullTimeout)
	l.cancelOut, l.outID = cancel, req.ID
	l.mu.Unlock()
	go func() {
		defer func() {
			for _, file := range readers {
				_ = file.Close()
			}
			cancel()
			l.mu.Lock()
			l.cancelOut, l.outID = nil, ""
			l.mu.Unlock()
		}()
		if !l.sendSelection(ctx, selection.offer, readers) {
			l.push(l.ctx, clipboardPiece{Type: clipboardFilesCancel, Offer: req.ID})
		}
	}()
}

func (l *ClipboardLink) sendSelection(ctx context.Context, offer ClipboardFileOffer, readers []io.ReadCloser) bool {
	buf := make([]byte, FileChunkBytes)
	for index, entry := range offer.Files {
		digest := sha256.New()
		for offset := int64(0); offset < entry.Size; {
			n, err := io.ReadFull(readers[index], buf[:min(int64(len(buf)), entry.Size-offset)])
			if err != nil {
				return false
			}
			part := buf[:n]
			_, _ = digest.Write(part)
			if !l.push(ctx, clipboardPiece{Type: clipboardFilesChunk, Offer: offer.ID,
				File: entry.ID, Offset: offset, Data: base64.StdEncoding.EncodeToString(part)}) {
				return false
			}
			offset += int64(n)
			timer := time.NewTimer(time.Duration(n) * time.Second / clipboardBytesPerSecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false
			case <-timer.C:
			}
		}
		if !l.push(ctx, clipboardPiece{Type: clipboardFilesFinish, Offer: offer.ID, File: entry.ID,
			SHA256: hex.EncodeToString(digest.Sum(nil))}) {
			return false
		}
	}
	return true
}

func (l *ClipboardLink) receive(piece clipboardPiece) {
	l.mu.Lock()
	var received, total int64
	var notify bool
	defer func() {
		l.mu.Unlock()
		if notify && l.onProgress != nil {
			l.onProgress(received, total)
		}
	}()
	if piece.Type == clipboardFilesCancel && l.outID != "" && piece.Offer == l.outID {
		l.cancelOut()
	}
	in := l.in
	if in == nil || in.offer.ID != piece.Offer {
		return
	}
	if piece.Type == clipboardFilesCancel || in.index < 0 || in.index >= len(in.offer.Files) {
		l.finishPull(errClipboardTransfer)
		return
	}
	entry := in.offer.Files[in.index]
	if piece.File != entry.ID {
		l.finishPull(errClipboardTransfer)
		return
	}
	if piece.Type == clipboardFilesFinish {
		if entry.Size == 0 && in.file == nil {
			if err := in.openFile(entry); err != nil {
				l.finishPull(err)
				return
			}
		}
		if in.file == nil || in.received != entry.Size || piece.SHA256 != hex.EncodeToString(in.digest.Sum(nil)) {
			l.finishPull(errClipboardTransfer)
			return
		}
		if err := in.file.Close(); err != nil {
			l.finishPull(err)
			return
		}
		in.paths = append(in.paths, in.file.Name())
		in.file, in.digest, in.received = nil, nil, 0
		in.index++
		if in.index == len(in.offer.Files) {
			received, total, notify = in.total, in.offer.TotalSize, true
			l.finishPull(nil)
		}
		return
	}
	part, err := base64.StdEncoding.DecodeString(piece.Data)
	if err != nil || len(part) == 0 || len(part) > FileChunkBytes || piece.Offset != in.received ||
		int64(len(part)) > entry.Size-in.received {
		l.finishPull(errClipboardTransfer)
		return
	}
	if in.file == nil {
		if err := in.openFile(entry); err != nil {
			l.finishPull(err)
			return
		}
	}
	if _, err := in.file.Write(part); err != nil {
		l.finishPull(err)
		return
	}
	_, _ = in.digest.Write(part)
	in.received += int64(len(part))
	in.total += int64(len(part))
	if in.total < in.offer.TotalSize {
		received, total, notify = in.total, in.offer.TotalSize, true
	}
}

// Done is closed when the clipboard link or its parent context ends.
func (l *ClipboardLink) Done() <-chan struct{} { return l.ctx.Done() }

func (l *ClipboardLink) Close() {
	l.cancel()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.local != nil {
		l.local.Close()
		l.local = nil
	}
	if l.in != nil {
		l.finishPull(errClipboardTransfer)
	}
	l.dropCacheLocked()
	l.remote, l.expires = ClipboardFileOffer{}, time.Time{}
}

func (l *ClipboardLink) Busy() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.in != nil || l.cancelOut != nil
}
