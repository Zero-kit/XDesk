package viewer

import (
	"encoding/json"

	"xdesk/server/internal/stream"

	"github.com/pion/webrtc/v4"
)

// mediaTransport decouples Session input/control sending from the underlying
// QUIC, WebRTC, or WS-Relay transport implementation.
type mediaTransport interface {
	SendInputRaw(raw []byte) bool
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

func (t quicMediaTransport) SendInputRaw(raw []byte) bool {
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
	writer := t.s.relayWS
	t.s.relayMu.Unlock()
	return writer != nil && writer.Send(prefix, raw)
}

func (t wsRelayMediaTransport) SendInputRaw(raw []byte) bool {
	return t.sendFramed(stream.RelayInput, raw)
}

func (t wsRelayMediaTransport) SendCtrlRaw(raw []byte, _ bool) bool {
	return t.sendFramed(stream.RelayControl, raw)
}

func (t webrtcMediaTransport) SendInputRaw(raw []byte) bool {
	t.s.pcMu.Lock()
	dc := t.s.inputDC
	ctrl := t.s.ctrlDC
	t.s.pcMu.Unlock()
	send := func(ch *webrtc.DataChannel) bool {
		if ch == nil || ch.ReadyState() != webrtc.DataChannelStateOpen {
			return false
		}
		if err := ch.Send(raw); err == nil {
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
	if len(raw) == 0 || s.ViewOnly() || s.hidden.Load() {
		return
	}
	s.activeTransport().SendInputRaw(raw)
}

func (s *Session) sendControlPacket(v any) bool {
	return s.sendControlPacketIf(v, nil)
}

func (s *Session) sendControlPacketIf(v any, valid func() bool) bool {
	fields, _ := v.(map[string]any)
	switch fields["type"] {
	case "mb", "input.reset", "shortcut", "input.type", "system.power":
		// Pick the route under the same lock as promotion and fallback.
		// A button-up that waited for a handover must reach the new route.
		s.inputPolicyMu.Lock()
		defer s.inputPolicyMu.Unlock()
		if valid != nil && !valid() {
			return false
		}
		if fields["type"] == "input.reset" {
			s.inputRelease.Store(0)
		} else {
			s.flushInputReleaseLocked()
			if s.hidden.Load() || s.closing.Load() {
				return false
			}
		}
		if active := s.routed(); active != s {
			return active.sendControlPacketIf(v, valid)
		}
	}
	if s.ViewOnly() {
		switch fields["type"] {
		case "stream.prefs", "stream.visibility", "clipboard.prefs", "audio.prefs", "relay.ping", "abr.telemetry",
			"keyframe.req", "capture.restart", "file.cancel",
			"display.select", "display.list":
		default:
			return false
		}
	}
	if fields["type"] == "key" && (s.hidden.Load() || s.closing.Load()) {
		return false
	}
	if fields["type"] == "input.reset" {
		s.releaseInputLocked()
	}
	if fields["type"] == "mb" {
		if fields["has_xy"] == true {
			// A click or drag endpoint already carries a newer position. Do
			// not send a pending hover after it and pull the pointer back.
			fields["pointer_seq"] = s.mouse.PositionedButton()
		} else if s.connected.Load() {
			s.mouse.DrainAim(s.sendControlRaw)
		}
	}
	if (valid != nil && !valid()) || !s.sendControlUnchecked(v) {
		return false
	}
	if fields["type"] == "mb" {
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
