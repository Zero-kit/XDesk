package viewer

import (
	"encoding/json"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

// mediaTransport decouples Session input/control sending from the underlying
// QUIC, WebRTC, or WS-Relay transport implementation.
type mediaTransport interface {
	SendInputRaw(raw []byte, binary bool) bool
	SendCtrlRaw(raw []byte, binary bool) bool
}

type quicMediaTransport struct{ s *Session }
type wsRelayMediaTransport struct{ s *Session }
type webrtcMediaTransport struct{ s *Session }

func (s *Session) activeTransport() mediaTransport {
	switch s.getMode() {
	case "quic":
		return quicMediaTransport{s}
	case "ws-relay":
		return wsRelayMediaTransport{s}
	default:
		return webrtcMediaTransport{s}
	}
}

func (t quicMediaTransport) SendInputRaw(raw []byte, _ bool) bool {
	t.s.quicMu.Lock()
	qc := t.s.quicClient
	t.s.quicMu.Unlock()
	if qc != nil && qc.SendInput(raw) == nil {
		t.s.inputSent.Add(1)
		return true
	}
	return false
}

func (t quicMediaTransport) SendCtrlRaw(raw []byte, _ bool) bool {
	t.s.quicMu.Lock()
	qc := t.s.quicClient
	t.s.quicMu.Unlock()
	if qc != nil && qc.SendCtrl(raw) == nil {
		t.s.inputSent.Add(1)
		return true
	}
	return false
}

func (t wsRelayMediaTransport) sendFramed(prefix byte, raw []byte) bool {
	t.s.relayMu.Lock()
	defer t.s.relayMu.Unlock()
	conn := t.s.relayWS
	if conn == nil {
		return false
	}
	pkt := make([]byte, 1+len(raw))
	pkt[0] = prefix
	copy(pkt[1:], raw)
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if conn.WriteMessage(websocket.BinaryMessage, pkt) == nil {
		t.s.inputSent.Add(1)
		return true
	}
	return false
}

func (t wsRelayMediaTransport) SendInputRaw(raw []byte, _ bool) bool {
	return t.sendFramed(0x04, raw)
}

func (t wsRelayMediaTransport) SendCtrlRaw(raw []byte, _ bool) bool {
	return t.sendFramed(0x03, raw)
}

func (t webrtcMediaTransport) SendInputRaw(raw []byte, binary bool) bool {
	t.s.pcMu.Lock()
	dc := t.s.inputDC
	ctrl := t.s.ctrlDC
	t.s.pcMu.Unlock()
	send := func(ch *webrtc.DataChannel) bool {
		if ch == nil || ch.ReadyState() != webrtc.DataChannelStateOpen {
			return false
		}
		var err error
		if binary {
			err = ch.Send(raw)
		} else {
			err = ch.SendText(string(raw))
		}
		if err == nil {
			t.s.inputSent.Add(1)
			return true
		}
		return false
	}
	if send(dc) {
		return true
	}
	return send(ctrl)
}

func (t webrtcMediaTransport) SendCtrlRaw(raw []byte, binary bool) bool {
	t.s.pcMu.Lock()
	dc := t.s.ctrlDC
	t.s.pcMu.Unlock()
	if dc == nil || dc.ReadyState() != webrtc.DataChannelStateOpen {
		return false
	}
	var err error
	if binary {
		err = dc.Send(raw)
	} else {
		err = dc.SendText(string(raw))
	}
	if err == nil {
		t.s.inputSent.Add(1)
		return true
	}
	return false
}

func (s *Session) sendInputBinary(raw []byte) {
	if len(raw) == 0 || s.ViewOnly() {
		return
	}
	s.lastInputUnixMs.Store(time.Now().UnixMilli())
	s.activeTransport().SendInputRaw(raw, true)
}

func (s *Session) sendControlPacket(v any) bool {
	fields, _ := v.(map[string]any)
	if fields["type"] == "key" || fields["type"] == "mb" || fields["type"] == "input.reset" {
		s.inputPolicyMu.Lock()
		defer s.inputPolicyMu.Unlock()
	}
	if s.ViewOnly() {
		switch fields["type"] {
		case "stream.prefs", "stream.visibility", "audio.prefs", "relay.ping", "abr.telemetry",
			"keyframe.req", "capture.restart", "file.cancel",
			"display.select", "display.list":
		default:
			return false
		}
	}
	if !s.sendControlUnchecked(v) {
		return false
	}
	switch fields["type"] {
	case "key":
		if key, ok := fields["vk"].(uint16); ok {
			if fields["down"] == true {
				if s.heldKeys == nil {
					s.heldKeys = make(map[uint16]bool)
				}
				s.heldKeys[key] = true
			} else {
				delete(s.heldKeys, key)
			}
		}
	case "mb":
		if button, ok := fields["btn"].(int); ok {
			if fields["dn"] == true {
				if s.heldButtons == nil {
					s.heldButtons = make(map[int]bool)
				}
				s.heldButtons[button] = true
			} else {
				delete(s.heldButtons, button)
			}
		}
	case "input.reset":
		clear(s.heldKeys)
		clear(s.heldButtons)
	}
	return true
}

func (s *Session) sendControlUnchecked(v any) bool {
	raw, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return s.activeTransport().SendCtrlRaw(raw, false)
}

func (s *Session) sendControlRaw(raw []byte) bool {
	if len(raw) == 0 || s.ViewOnly() {
		return false
	}
	return s.activeTransport().SendCtrlRaw(raw, true)
}
