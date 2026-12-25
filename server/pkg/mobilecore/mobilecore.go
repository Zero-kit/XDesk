// Package mobilecore exposes a gomobile-friendly wrapper around the pure-Go
// XDesk viewer session (QUIC, WebRTC, WS-Relay, Opus decode, binary input).
package mobilecore

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"sync"

	"xdesk/server/internal/messages"
	"xdesk/server/internal/viewer"
)

// SetLanguage applies the Android application language to stream callbacks.
func SetLanguage(tag string) { viewer.SetLanguage(tag) }

// ControlMessage resolves structured host replies for the Android launcher.
func ControlMessage(code, argsJSON, fallback string) string {
	var args []string
	if argsJSON != "" && json.Unmarshal([]byte(argsJSON), &args) != nil {
		return fallback
	}
	return messages.Text(code, args, fallback, viewer.English())
}

// Config holds connection and preference settings passed from Kotlin/Swift.
// All fields use gomobile-compatible primitive types.
type Config struct {
	ServerURL        string
	Token            string
	DeviceID         string
	DeviceName       string
	Quality          string // "low" | "balanced" | "high"
	FPSCap           int    // 30 | 60 | 120 | 144
	Chroma444        bool
	Codec            string // "auto" | "h265" | "h264" | "av1"
	TransportMode    string // "auto" | "turn" | "ws-relay"
	AudioEnabled     bool
	ViewOnly         bool
	ClipboardEnabled bool
	ABREnabled       bool
}

// Listener receives callbacks from the Go streaming engine.
// Video frames are Annex-B NALUs; audio frames are interleaved stereo 48kHz PCM16 LE.
type Listener interface {
	OnVideoFrame(annexB []byte, codec string)
	OnAudioPCM(pcm16LE []byte)
	OnStatus(status string)
	OnError(msg string)
	OnStreamState(quality string, fps int, bitrateKbps int, pipeline string)
	OnCursorState(locked bool, x int, y int)
	OnCursorShape(shape string)
	OnClipboard(text string)
	OnVideoRotation(degrees int)
	OnGamepadRumble(index int, large int, small int)
	OnStats(statsLine string)
	OnDisplay(name string)
	OnDisplays(tabsJSON string)
}

// Session wraps viewer.Session with a gomobile-safe lifecycle.
type Session struct {
	mu      sync.Mutex
	session *viewer.Session
	started bool
	closed  bool
}

// NewSession constructs a mobile viewer session bound to the given Config and Listener.
func NewSession(cfg *Config, listener Listener) *Session {
	if cfg == nil {
		cfg = &Config{}
	}
	quality := cfg.Quality
	if quality == "" {
		quality = "balanced"
	}
	fpsCap := cfg.FPSCap
	if fpsCap <= 0 {
		fpsCap = 60
	}
	codec := cfg.Codec
	if codec == "" {
		codec = "auto"
	}
	transport := cfg.TransportMode
	if transport == "" {
		transport = "auto"
	}

	vcfg := viewer.Config{
		WaitForPresentation: true,
		ParallelDirect:      true,
		ViewOnly:            cfg.ViewOnly,
		AudioEnabled:        cfg.AudioEnabled,
		ClipboardEnabled:    cfg.ClipboardEnabled,
		ABREnabled:          cfg.ABREnabled,
		Codec:               codec,
		SmartMouseMode:      "auto",
		TransportMode:       transport,
		ServerURL:           cfg.ServerURL,
		Token:               cfg.Token,
		DeviceID:            cfg.DeviceID,
		DeviceName:          cfg.DeviceName,
		Quality:             quality,
		FPSCap:              fpsCap,
		Chroma444:           cfg.Chroma444,
	}

	var pcmBuf []byte
	vcb := viewer.Callbacks{
		OnVideoFrame: func(annexB []byte, codec string) {
			if listener != nil && len(annexB) > 0 {
				// gomobile already copies []byte across JNI into a fresh Java byte[]; avoid double copying.
				listener.OnVideoFrame(annexB, codec)
			}
		},
		OnPCM: func(samples []int16) {
			if listener == nil {
				return
			}
			if len(samples) == 0 {
				listener.OnAudioPCM(nil)
				return
			}
			need := len(samples) * 2
			if cap(pcmBuf) < need {
				pcmBuf = make([]byte, need)
			} else {
				pcmBuf = pcmBuf[:need]
			}
			for i, s := range samples {
				binary.LittleEndian.PutUint16(pcmBuf[i*2:], uint16(s))
			}
			out := make([]byte, need)
			copy(out, pcmBuf)
			listener.OnAudioPCM(out)
		},
		OnStatus: func(status string) {
			if listener != nil {
				listener.OnStatus(status)
			}
		},
		OnError: func(msg string) {
			if listener != nil {
				listener.OnError(msg)
			}
		},
		OnStreamState: func(quality string, fps, bitrate int, pipeline string) {
			if listener != nil {
				listener.OnStreamState(quality, fps, bitrate, pipeline)
			}
		},
		OnCursorState: func(locked bool, x, y int) {
			if listener != nil {
				listener.OnCursorState(locked, x, y)
			}
		},
		OnCursorShape: func(shape string) {
			if listener != nil {
				listener.OnCursorShape(shape)
			}
		},
		OnClipboard: func(text string) {
			if listener != nil {
				listener.OnClipboard(text)
			}
		},
		OnVideoRotation: func(degrees int) {
			if listener != nil {
				listener.OnVideoRotation(degrees)
			}
		},
		OnGamepadRumble: func(index int, large, small uint8) {
			if listener != nil {
				listener.OnGamepadRumble(index, int(large), int(small))
			}
		},
		OnStats: func(statsLine string) {
			if listener != nil {
				listener.OnStats(statsLine)
			}
		},
		OnDisplays: func(tabs []viewer.DisplayTab) {
			if listener != nil {
				if tabs == nil {
					tabs = []viewer.DisplayTab{}
				}
				data, _ := json.Marshal(tabs)
				listener.OnDisplays(string(data))
			}
		},
		OnDisplay: func(name string) {
			if listener != nil {
				listener.OnDisplay(name)
			}
		},
	}

	return &Session{
		session: viewer.NewSession(vcfg, vcb),
	}
}

// Start begins connecting in a background goroutine.
func (s *Session) Start() {
	s.mu.Lock()
	if s.started || s.closed || s.session == nil {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.session.StartAsync(context.Background())
	s.mu.Unlock()
}

// Close tears down the session and releases all network resources.
func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	vs := s.session
	s.session = nil
	s.mu.Unlock()

	if vs != nil {
		vs.Close()
	}
}

func (s *Session) active() *viewer.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session
}

func (s *Session) SetViewOnly(on bool) {
	if vs := s.active(); vs != nil {
		vs.SetViewOnly(on)
	}
}

func (s *Session) SetHidden(hidden bool) {
	if vs := s.active(); vs != nil {
		vs.SetHidden(hidden)
	}
}

func (s *Session) SendMouseAbs(nx, ny float64) {
	if vs := s.active(); vs != nil {
		vs.SendMouseAbs(nx, ny)
	}
}

func (s *Session) SendMouseRel(dx, dy int) {
	if vs := s.active(); vs != nil {
		vs.SendMouseRel(dx, dy)
	}
}

func (s *Session) SendMouseButton(btn int, down bool, nx, ny float64) {
	if vs := s.active(); vs != nil {
		vs.SendMouseButton(btn, down, nx, ny)
	}
}

func (s *Session) SendMouseButtonRel(btn int, down bool) {
	if vs := s.active(); vs != nil {
		vs.SendMouseButtonRel(btn, down)
	}
}

func (s *Session) SendMouseWheelXY(dx, dy int) {
	if vs := s.active(); vs != nil {
		vs.SendMouseWheelXY(dx, dy)
	}
}

func (s *Session) SendKey(vk int, down bool) {
	if vs := s.active(); vs != nil && vk > 0 && vk <= 0xffff {
		vs.SendKey(uint16(vk), down)
	}
}

func (s *Session) SendShortcut(combo string) {
	if vs := s.active(); vs != nil {
		vs.SendShortcut(combo)
	}
}

func (s *Session) SendTypeText(text string) bool {
	if vs := s.active(); vs != nil {
		return vs.SendTypeText(text)
	}
	return false
}

func (s *Session) SendClipboard(text string) bool {
	if vs := s.active(); vs != nil {
		return vs.SendClipboard(text)
	}
	return false
}

func (s *Session) SendGamepadState(index, buttons, lt, rt, lx, ly, rx, ry int) {
	if vs := s.active(); vs != nil {
		vs.SendGamepadState(index, uint16(buttons), uint8(lt), uint8(rt), int16(lx), int16(ly), int16(rx), int16(ry))
	}
}

func (s *Session) SetAudio(on bool) {
	if vs := s.active(); vs != nil {
		vs.SetAudio(on)
	}
}

func (s *Session) SetTransportMode(mode string) {
	if vs := s.active(); vs != nil {
		vs.SetTransportMode(mode)
	}
}

func (s *Session) SendStreamPrefs(quality string, fpsCap int) {
	if vs := s.active(); vs != nil {
		vs.SendStreamPrefs(quality, fpsCap)
	}
}

func (s *Session) SetChroma444(on bool) {
	if vs := s.active(); vs != nil {
		vs.SetChroma444(on)
	}
}

func (s *Session) RequestCodec(codec string) {
	if vs := s.active(); vs != nil {
		vs.RequestCodec(codec)
	}
}

func (s *Session) VideoPresented() {
	if vs := s.active(); vs != nil {
		vs.VideoPresented()
	}
}

func (s *Session) PreferH264() {
	if vs := s.active(); vs != nil {
		vs.PreferH264()
	}
}

func (s *Session) RequestKeyframe() {
	if vs := s.active(); vs != nil {
		vs.RequestKeyframe()
	}
}

func (s *Session) RefreshStream() {
	if vs := s.active(); vs != nil {
		vs.RefreshStream()
	}
}

func (s *Session) SelectDisplay(id int64) bool {
	if vs := s.active(); vs != nil && id >= 0 && id <= 1<<32-1 {
		return vs.SelectDisplay(uint32(id))
	}
	return false
}

func (s *Session) ChangeWirelessDisplay(command string, id int64, width, height, hz int) bool {
	if vs := s.active(); vs != nil && id >= 0 && id <= 1<<32-1 {
		return vs.ChangeWirelessDisplay(command, uint32(id), viewer.DisplayMode{Width: width, Height: height, RefreshRate: hz})
	}
	return false
}

func (s *Session) DisplayOperationPending() bool {
	vs := s.active()
	return vs != nil && vs.DisplayOperationPending()
}

func (s *Session) CycleDisplay() bool {
	if vs := s.active(); vs != nil {
		return vs.CycleDisplay()
	}
	return false
}

func (s *Session) SetPrivacyBlackout(on bool) {
	if vs := s.active(); vs != nil {
		vs.SetPrivacyBlackout(on)
	}
}

func (s *Session) SendPowerAction(action string) {
	if vs := s.active(); vs != nil {
		vs.SendPowerAction(action)
	}
}

func (s *Session) MetricsJSON(videoW, videoH int) string {
	if vs := s.active(); vs != nil {
		return vs.MetricsJSON(videoW, videoH)
	}
	return "{}"
}
