// Package capturepipe reads bounded, complete pictures from local encoders.
// It owns framing only. Process lifecycle and transport stay with the agent.
package capturepipe

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"

	"xdesk/server/internal/stream"
)

// ReadAVI extracts one picture from a non-seekable RIFF stream. The transport gets
// the original Annex B access units, including every slice of large pictures.
// Waiting for another NAL start code can hold the last update indefinitely.
func ReadAVI(r *bufio.Reader) ([]byte, error) {
	// FFmpeg and wf-recorder both support AVI on a non-seekable pipe, including
	// FFmpeg releases that predate -stats_mux_pre. Walk RIFF chunks rather than
	// searching for a magic string that may also occur inside a header or slice.
	var header [8]byte
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return nil, err
		}
		tag := string(header[:4])
		n := int64(binary.LittleEndian.Uint32(header[4:]))
		if tag == "RIFF" || tag == "LIST" {
			// Container lengths may be unknown (0xffffffff). Only consume
			// the four-byte type; the following chunks carry their own sizes.
			if _, err := r.Discard(4); err != nil {
				return nil, err
			}
			continue
		}
		if n > stream.MaxVideoFrameSize {
			return nil, fmt.Errorf("oversize AVI chunk %q (%d bytes)", tag, n)
		}
		// VFR gaps produce empty chunks. Skip them without transmitting
		// duplicate pictures. RIFF pads odd-sized chunks to two bytes.
		if n == 0 || (tag != "00dc" && tag != "00db") {
			if _, err := r.Discard(int(n + n%2)); err != nil {
				return nil, err
			}
			continue
		}
		data := make([]byte, n+n%2)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, err
		}
		return data[:n], nil
	}
}

const (
	MultipartBoundary       = "xdesk-frame"
	multipartLineLimit      = 8 << 10
	multipartHeaderBudget   = 256 << 10
	multipartLineCountLimit = 64
)

// Keep only a bounded prefix of each line, and spend the same budget on
// discarded bytes so a malformed producer cannot stall the parser indefinitely.
func readMultipartLine(r *bufio.Reader, budget *int) (string, bool, error) {
	var prefix []byte
	oversize := false
	for {
		part, err := r.ReadSlice('\n')
		*budget -= len(part)
		if *budget < 0 {
			if len(prefix) == 0 {
				prefix = part
			}
			return "", false, fmt.Errorf("multipart headers exceed %d bytes near %.80q", multipartHeaderBudget, prefix)
		}
		if err == io.EOF && (len(part) != 0 || len(prefix) != 0) {
			if len(prefix) == 0 {
				prefix = part
			}
			return "", false, fmt.Errorf("unterminated multipart header line near %.80q: %w", prefix, io.ErrUnexpectedEOF)
		}
		if err != nil && err != bufio.ErrBufferFull {
			return "", false, err
		}
		if prefix == nil && err == nil && len(part) <= multipartLineLimit {
			return string(part), false, nil
		}
		keep := min(len(part), multipartLineLimit-len(prefix))
		prefix = append(prefix, part[:keep]...)
		oversize = oversize || keep < len(part)
		if err == nil {
			return string(prefix), oversize, nil
		}
	}
}

// ReadMultipart synchronizes with the muxer and consumes one access unit.
// Waiting for the next boundary after the payload would delay an idle desktop.
func ReadMultipart(r *bufio.Reader) ([]byte, error) {
	const boundary = "--" + MultipartBoundary
	var inPart bool
	var lastField string
	size, budget := 0, multipartHeaderBudget
	for i := 0; i < multipartLineCountLimit; i++ {
		line, oversize, err := readMultipartLine(r, &budget)
		if err != nil {
			if err == io.EOF && (inPart || lastField != "") {
				return nil, fmt.Errorf("incomplete multipart headers near %.80q: %w", lastField, io.ErrUnexpectedEOF)
			}
			return nil, err
		}
		field := strings.TrimSpace(line)
		if field != "" {
			lastField = field[:min(len(field), 80)]
		}
		if !inPart {
			if !oversize && field == boundary+"--" {
				return nil, io.EOF
			}
			inPart = !oversize && field == boundary
			continue
		}
		key, value, hasValue := strings.Cut(field, ":")
		if hasValue && strings.EqualFold(strings.TrimSpace(key), "Content-Length") {
			if size != 0 {
				return nil, fmt.Errorf("duplicate multipart Content-Length near %.80q", field)
			}
			if oversize {
				return nil, fmt.Errorf("oversize multipart Content-Length near %.80q", field)
			}
			size, err = strconv.Atoi(strings.TrimSpace(value))
			if err != nil || size <= 0 || size > stream.MaxVideoFrameSize {
				return nil, fmt.Errorf("invalid multipart packet size near %.80q", field)
			}
		}
		if oversize {
			continue
		}
		if field == boundary || field == boundary+"--" {
			return nil, fmt.Errorf("multipart boundary before end of headers near %.80q", field)
		}
		if field == "" {
			if size == 0 {
				return nil, fmt.Errorf("missing multipart Content-Length near %.80q", lastField)
			}
			data := make([]byte, size)
			_, err := io.ReadFull(r, data)
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return data, err
		}
	}
	return nil, fmt.Errorf("multipart headers exceed %d lines near %.80q", multipartLineCountLimit, lastField)
}
