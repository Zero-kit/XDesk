package hostagent

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"xdesk/server/internal/hostagent/capture"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

var av1Sample = []byte{0x12, 0, 0x0a, 2, 0, 0, 0x32, 2, 0, 0}

const testSDPHeader = "v=0\r\no=- 1 1 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\n"
const testAVC = "m=video 9 UDP/TLS/RTP/SAVPF 96\r\na=rtpmap:96 H264/90000\r\n"
const testAllFormats = testSDPHeader + "m=video 9 UDP/TLS/RTP/SAVPF 96 99 100\r\na=rtpmap:96 H264/90000\r\na=rtpmap:99 H265/90000\r\na=rtpmap:100 AV1/90000\r\n"

func TestRTCOfferScope(t *testing.T) {
	const hevc = "m=video 9 UDP/TLS/RTP/SAVPF 99\r\na=rtpmap:99 H265/90000\r\n"
	const avc = testSDPHeader + testAVC
	for _, tc := range []struct{ raw, request, want string }{
		{testAllFormats, codecH264, codecH264}, {testAllFormats, codecAV1, codecAV1}, {testAllFormats, "", codecHEVC},
		{avc + hevc + "a=inactive\r\n", codecHEVC, codecH264},
		{avc + hevc + "a=sendonly\r\n", codecHEVC, codecH264},
		{avc + hevc + "a=recvonly\r\n", codecHEVC, codecHEVC},
		{avc + "m=video 0 UDP/TLS/RTP/SAVPF 99\r\na=rtpmap:99 H265/90000\r\n", "", codecH264},
		{avc + "m=audio 9 UDP/TLS/RTP/SAVPF 99\r\na=rtpmap:99 H265/90000\r\n", "", codecH264},
		{avc + "a=rtpmap:99 H265/90000\r\n", "", codecH264},
		{avc + "a=rtpmap:100 AV1/90000\r\n", codecAV1, codecH264},
		{testSDPHeader + "a=inactive\r\n" + hevc, "", ""},
		{testSDPHeader + "a=inactive\r\n" + hevc + "a=recvonly\r\n", "", codecHEVC},
		{testSDPHeader + hevc, codecH264, ""},
		{"a=rtpmap:99 H265/90000", "", ""},
	} {
		if got := rtcCaptureCodec(tc.raw, tc.request, "windows", false, false); got != tc.want {
			t.Errorf("%q request=%s: %q want %q", tc.raw, tc.request, got, tc.want)
		}
	}
}

func TestRTCVideoNegotiation(t *testing.T) {
	w, err := newRTCWriter(context.Background(), false, codecAV1)
	if err != nil {
		t.Fatal(err)
	}
	if w.Codec().MimeType != webrtc.MimeTypeAV1 || captureError(w, "") != "av1_unavailable" {
		t.Fatal("wrong track")
	}
	w.video.waitKey = true
	if err := w.WriteSample(media.Sample{Data: av1Sample}); err != nil || len(w.video.frames) != 1 || !w.video.frames[0].key {
		t.Fatal("AV1 recovery frame dropped")
	}
	packets := w.packets.Packetize(av1Sample, 1)
	if len(packets) == 0 || packets[0].Payload[0]&8 == 0 || !packets[len(packets)-1].Marker {
		t.Fatal("AV1 RTP lacks a new sequence or final marker")
	}
	w.SetActiveCodec(false)
	if err := w.WriteSample(media.Sample{Data: av1Sample}); err == nil {
		t.Fatal("cross-codec frame on AV1 RTP track")
	}
	ps := &peerSession{relayCtrlCh: make(chan []byte, 2)}
	for _, codec := range []string{codecAV1, codecHEVC} {
		w.codec = codec
		expected := codec + "_unavailable"
		ps.applied = capture.State{Error: captureError(w, "")}
		new(Agent).publishCaptureState(ps, nil)
		if len(ps.relayCtrlCh) != 1 {
			t.Fatal("expected a single codec fallback notification")
		}
		var status map[string]string
		if json.Unmarshal((<-ps.relayCtrlCh)[1:], &status) != nil || status["type"] != "host.status" || status["status"] != "error" || status["error"] != expected {
			t.Fatal(status)
		}
	}
}

func TestHDR10Transport(t *testing.T) {
	for _, codec := range []string{codecHEVC, codecAV1, codecH264, ""} {
		if supportsHDR10(false, codec, false) || supportsHDR10(true, codec, true) || supportsHDR10(true, codec, false) != (codec == codecHEVC) {
			t.Fatal(codec)
		}
	}
	w := &wsSampleWriter{ctx: context.Background(), ch: make(chan relayFrame, 1), frameType: 1, startTime: time.Now()}
	for _, tt := range []struct {
		codec       string
		hdr         bool
		flags, quic byte
	}{
		{codecHEVC, true, 2 | stream.RelayFlagHDR10, qstream.CodecH265 | qstream.CodecFlagHDR10},
		{codecHEVC, false, 2, qstream.CodecH265},
		{codecHEVC, true, 2 | stream.RelayFlagHDR10, qstream.CodecH265 | qstream.CodecFlagHDR10},
		{codecH264, false, 0, qstream.CodecH264},
		{codecAV1, true, 4, qstream.CodecAV1},
	} {
		data := []byte{0, 0, 1, 0x26, 1}
		if tt.codec == codecAV1 {
			data = av1Sample
			w.SetVideoFormat(codecAV1, true)
		} else {
			if tt.codec == codecH264 {
				data = []byte{0, 0, 1, 0x65, 1}
			}
			capture.SetActiveVideo(w, tt.codec == codecHEVC, tt.hdr)
		}
		if err := w.WriteSample(media.Sample{Data: data}); err != nil {
			t.Fatal(err)
		}
		select {
		case f := <-w.ch:
			if f.data[1] != tt.flags|1 || w.quicCodec() != tt.quic {
				t.Fatalf("codec %s HDR %v, got ws=%x quic=%x", tt.codec, tt.hdr, f.data[1], w.quicCodec())
			}
			w.takeVideo(f, f.at)
		default:
			t.Fatal("keyframe missing")
		}
	}
}

func TestHDR10SPS(t *testing.T) {
	// FFmpeg 7.1 libx265, Main10 4:2:0 PQ studio range, 64x64.
	b, err := hex.DecodeString("00000142010102200000030090000003000003001ea0208104d96e92930bc05a848804820000030002000003003210")
	if err != nil || !stream.HDR10SPS(b) {
		t.Fatal("valid Main10 rejected")
	}
	for i := 0; i < 32; i++ {
		if stream.HDR10SPS(b[:i]) {
			t.Fatalf("accepted truncated SPS %d", i)
		}
	}
	b[6] = 1
	if stream.HDR10SPS(b) {
		t.Fatal("accepted Main profile")
	}
	b[6] = 2
	b[33] ^= 1
	if stream.HDR10SPS(b) {
		t.Fatal("accepted mismatched VUI")
	}
}
