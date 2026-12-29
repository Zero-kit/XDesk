// Package controlwire decodes the host's flat JSON control protocol.
// Permission checks, session state and platform actions belong to the agent.
package controlwire

import "encoding/json"

// Message borrows the input until Payload returns. Only routing fields are
// decoded before the agent has checked the session's permissions.
type Message struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Standby *bool  `json:"standby"`
	raw     []byte
}

func Parse(raw []byte) (Message, error) {
	var msg Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		return Message{}, err
	}
	msg.raw = raw
	return msg, nil
}

// Payload decodes only fields used by this command family. In particular,
// unrelated text and file data are never materialized for input or telemetry.
// Commands with no additional fields return nil.
func (msg Message) Payload() (any, error) {
	var body any
	switch msg.Type {
	case "relay.ping":
		body = &Ping{}
	case "abr.telemetry":
		body = &Telemetry{}
	case "clipboard.prefs", "audio.prefs", "stream.prefs":
		body = &Preferences{}
	case "display.extend", "display.mode", "display.remove", "display.select":
		body = &Display{}
	case "capture.restart", "stream.visibility":
		body = &Capture{}
	case "keyframe.req":
		body = &Refresh{}
	case "gamepad.reset", "key", "input.type", "mb", "shortcut":
		body = &Input{}
	case "clipboard.text", "clipboard.image.start", "clipboard.image.chunk":
		body = &Clipboard{}
	case "file.probe", "file.start", "file.cancel", "fs.list", "fs.get", "fs.get.rate", "fs.get.cancel", "fs.mkdir", "fs.delete", "fs.rename":
		body = &Files{}
	case "mic.start", "mic.stop":
		body = &Microphone{}
	case "system.power":
		body = &Power{}
	case "privacy.toggle":
		body = &Privacy{}
	case "pty.open", "pty.input", "pty.resize", "pty.close":
		body = &Terminal{}
	default:
		return nil, nil
	}
	if err := json.Unmarshal(msg.raw, body); err != nil {
		return nil, err
	}
	return body, nil
}

type VideoPreferences struct {
	ABREnabled     *bool  `json:"abr_enabled"`
	RemoteCursor   *bool  `json:"remote_cursor"`
	CursorOverlay  *bool  `json:"cursor_overlay"`
	HDR10          *bool  `json:"hdr10"`
	Chroma444      *bool  `json:"chroma_444"`
	WSHEVC         *bool  `json:"ws_hevc"`
	Quality        string `json:"quality"`
	Codec          string `json:"codec"`
	AutoAV1        bool   `json:"auto_av1"`
	FPSCap         int    `json:"fps_cap"`
	VideoLimitKbps int    `json:"video_limit_kbps"`
	BitrateKbps    int    `json:"bitrate_kbps"`
}

type Ping struct {
	TS float64 `json:"ts"`
}

type Telemetry struct {
	RTTMs        int64   `json:"rtt_ms"`
	LossPct      float64 `json:"loss_pct"`
	DroppedDelta int64   `json:"dropped_delta"`
}

type Preferences struct {
	VideoPreferences
	AudioEnabled  *bool   `json:"audio_enabled"`
	ClipboardMode *string `json:"clipboard_mode"`
}

type Display struct {
	RefreshRate int    `json:"refresh_rate"`
	AddDisplay  bool   `json:"add_display"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	DisplayID   uint32 `json:"display_id"`
}

type Capture struct {
	Hidden *bool `json:"hidden"`
}

type Refresh struct {
	RelayCongested bool `json:"relay_congested"`
}

type Input struct {
	GamepadSeq uint32  `json:"gamepad_seq"`
	VK         uint16  `json:"vk"`
	Down       bool    `json:"down"`
	Text       string  `json:"text"`
	Combo      string  `json:"combo"`
	Btn        int     `json:"btn"`
	Dn         bool    `json:"dn"`
	HasXY      bool    `json:"has_xy"`
	PointerSeq uint32  `json:"pointer_seq"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
}

type Clipboard struct {
	Text    string `json:"text"`
	PasteID string `json:"paste_id"`
	Hash    string `json:"hash"`
	Size    int64  `json:"size"`
	Chunks  int    `json:"chunks"`
	Index   int    `json:"index"`
	Data    string `json:"data"`
}

type Files struct {
	Name    string `json:"name"`
	NewName string `json:"new_name"`
	Dir     string `json:"dir"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Chunks  int    `json:"chunks"`
	Offset  int64  `json:"offset"`
	SHA256  string `json:"sha256"`
	Rate    int    `json:"rate"`
}

type Microphone struct {
	Mic uint32 `json:"mic"`
}

type Power struct {
	Action string `json:"action"`
}

type Privacy struct {
	Enabled *bool `json:"enabled"`
}

type Terminal struct {
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	Data string `json:"data"`
}
