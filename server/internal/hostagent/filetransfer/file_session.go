// Package filetransfer serves authorized file requests independently of
// the signaling, relay, QUIC and WebRTC transports.
package filetransfer

import (
	"context"
	"encoding/json"
	"sync"

	"xdesk/server/internal/hostagent/controlwire"
	"xdesk/server/internal/stream"
)

// Channel provides ordered replies, cancellable download writes, transport
// backpressure and audit events without exposing the host's peer session.
type Channel struct {
	Reply func([]byte)
	Send  func(context.Context, []byte, bool) bool
	Ready func() bool
	Audit func(string)
}

type Session struct {
	rootCtx     context.Context
	channel     Channel
	fileRecv    fileReceiver
	fsCancelMu  sync.Mutex
	fsDownloads map[string]*fsDownload
}

func New(ctx context.Context, service bool, channel Channel) *Session {
	s := &Session{rootCtx: ctx, channel: channel}
	s.fileRecv.access.acquire = func() (fileScope, error) { return acquireFileScope(service) }
	return s
}

func (ps *Session) Close() { ps.fileRecv.close() }

func (ps *Session) Chunk(raw []byte) {
	if ps.rootCtx.Err() != nil {
		return
	}
	if id, idx, data, ok := stream.DecodeFileChunk(raw); ok {
		if done, savedPath, err := ps.fileRecv.addChunk(id, idx, data); done {
			if err != nil {
				ps.sendFileAck(id, false, "", err.Error())
			} else {
				ps.sendFileAck(id, true, savedPath, "")
			}
		}
	}
}

// Command processes ordered actions immediately. The caller starts any
// returned job after registration, so cancellation cannot overtake a download.
func (ps *Session) Command(kind, id string, pkt *controlwire.Files) func() {
	if ps.rootCtx.Err() != nil {
		return nil
	}
	switch kind {
	case "file.probe":
		off := ps.fileRecv.probe(pkt.Name, pkt.Dir, pkt.Size, pkt.SHA256)
		resp, _ := json.Marshal(map[string]any{
			"type":   "file.probe.res",
			"id":     id,
			"offset": off,
		})
		ps.channel.Reply(resp)
	case "file.start":
		if err := ps.fileRecv.start(id, pkt.Name, pkt.Dir, pkt.Size, pkt.Chunks, pkt.Offset, pkt.SHA256); err != nil {
			ps.sendFileAck(id, false, "", err.Error())
		}
	case "file.cancel":
		ps.fileRecv.cancel(id)
	case "fs.list":
		return func() { ps.handleFSList(pkt.Path) }
	case "fs.get":
		ctx, cleanup := ps.registerFSGet(id, pkt.Rate)
		return func() {
			defer cleanup()
			ps.handleFSGet(ctx, id, pkt.Path, pkt.Offset)
		}
	case "fs.get.rate":
		ps.fsCancelMu.Lock()
		if download := ps.fsDownloads[id]; download != nil {
			download.setRate(pkt.Rate)
		}
		ps.fsCancelMu.Unlock()
	case "fs.get.cancel":
		ps.cancelFSGet(id)
	case "fs.mkdir":
		return func() { ps.handleFSMkdir(pkt.Dir, pkt.Name) }
	case "fs.delete":
		return func() { ps.handleFSDelete(pkt.Path) }
	case "fs.rename":
		return func() { ps.handleFSRename(pkt.Path, pkt.NewName) }
	}
	return nil
}
