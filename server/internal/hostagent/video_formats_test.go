package hostagent

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"xdesk/server/internal/qstream"
	"xdesk/server/internal/stream"
)

var av1Sample = []byte{0x12, 0, 0x0a, 2, 0, 0, 0x32, 2, 0, 0}

func TestAV1IVFFrames(t *testing.T) {
	var h [32]byte
	copy(h[:], "DKIF")
	copy(h[8:], "AV01")
	h[6], h[12], h[14] = 32, 64, 64
	frame := func(data []byte) []byte {
		b := make([]byte, 12)
		binary.LittleEndian.PutUint32(b, uint32(len(data)))
		return append(b, data...)
	}
	delta := []byte{0x12, 0, 0x32, 2, 0x20, 0}
	raw := append(append(h[:], frame(av1Sample)...), frame(delta)...)
	r := iotest.OneByteReader(bytes.NewReader(raw))
	var ivf av1IVFReader
	for _, want := range [][]byte{av1Sample, delta} {
		got, err := ivf.read(r)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("got %x, %v", got, err)
		}
	}
	if _, err := ivf.read(r); err != io.EOF {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, raw[:41], raw[:47], append(h[:], frame(delta)...), append(h[:], frame(nil)...), append(h[:], bytes.Repeat([]byte{255}, 12)...), append([]byte{'X'}, raw[1:]...)} {
		if _, err := new(av1IVFReader).read(bytes.NewReader(bad)); err == nil {
			t.Fatalf("accepted invalid IVF: %x", bad)
		}
	}
	count := 0
	for _, cand := range windowsDXGICandidates(60, 5000, false, true, false, false, 2, 1) {
		if !cand.isAV1 {
			continue
		}
		count++
		args := strings.Join(cand.args, " ")
		if strings.Contains(args, "-stats_mux_pre") || !strings.Contains(args, "-f ivf pipe:1") || !strings.Contains(args, "-bf 0") || !strings.Contains(args, "-flush_packets 1") {
			t.Error(args)
		}
	}
	if count < 3 {
		t.Fatal("missing AV1 hardware candidates")
	}
}

func TestRTCVideoNegotiation(t *testing.T) {
	sdp := "a=rtpmap:99 H265/90000\r\na=rtpmap:100 AV1/90000\r\n"
	for _, tt := range []struct{ sdp, request, want string }{
		{sdp, codecH264, codecH264}, {sdp, codecAV1, codecAV1}, {sdp, "", codecHEVC},
		{"a=rtpmap:100 AV1/90000", "", codecH264}, {"a=rtpmap:100 XAV1/90000", codecAV1, codecH264},
	} {
		if got := rtcOfferCodec(tt.sdp, tt.request); got != tt.want {
			t.Errorf("request %q: %s", tt.request, got)
		}
	}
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
		ps.applied = captureState{Error: captureError(w, "")}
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
			w.setVideoFormat(codecAV1, true)
		} else {
			if tt.codec == codecH264 {
				data = []byte{0, 0, 1, 0x65, 1}
			}
			setActiveVideo(w, tt.codec == codecHEVC, tt.hdr)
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

func syntheticVideo(t *testing.T, in []byte, args ...string) []byte {
	t.Helper()
	bin := os.Getenv("XDESK_TEST_FFMPEG")
	if bin == "" {
		t.Skip("set XDESK_TEST_FFMPEG for synthetic encoder vectors")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append([]string{"-loglevel", "error", "-nostdin", "-threads", "1", "-filter_threads", "1"}, args...)...)
	cmd.Stdin = bytes.NewReader(in)
	var logs bytes.Buffer
	cmd.Stderr = &logs
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, logs.String())
	}
	return out
}

func TestHDR10SyntheticReference(t *testing.T) {
	// The float planar input is a reference for the D3D11 conversion. Avoid
	// swscale's packed-FP16 to planar path, which can clip at SDR white.
	const w = 64
	var pixels bytes.Buffer
	for range 3 {
		for _, v := range []float32{0, 1, 5, 12.5} {
			for range w * w / 4 {
				binary.Write(&pixels, binary.LittleEndian, math.Float32bits(v))
			}
		}
	}
	filter := "zscale=matrixin=gbr:transferin=linear:primariesin=bt709:rangein=full:matrix=2020_ncl:transfer=smpte2084:primaries=bt2020:range=limited:npl=80,format=yuv420p10le,format=p010le"
	raw := syntheticVideo(t, pixels.Bytes(), "-f", "rawvideo", "-s", "64x64", "-pix_fmt", "gbrpf32le", "-i", "pipe:0", "-vf", filter, "-frames:v", "1", "-threads", "1", "-f", "rawvideo", "pipe:1")
	if len(raw) != w*w*3 {
		t.Fatal(len(raw))
	}
	for i, want := range []int{64, 490, 636, 723} {
		got := int(binary.LittleEndian.Uint16(raw[i*w*w/2:]) >> 6)
		if got < want-1 || got > want+1 {
			t.Errorf("PQ[%d]=%d, want %d", i, got, want)
		}
	}
	hevc := syntheticVideo(t, raw, "-f", "rawvideo", "-s", "64x64", "-pix_fmt", "p010le", "-i", "pipe:0", "-frames:v", "1", "-threads", "1", "-c:v", "libx265", "-x265-params", "pools=none:frame-threads=1:log-level=error:bframes=0:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc", "-tune", "zerolatency", "-preset", "ultrafast", "-pix_fmt", "yuv420p10le", "-color_range", "tv", "-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc", "-profile:v", "main10", "-f", "hevc", "pipe:1")
	if !decoderReady(hevc, true) || !stream.HDR10SPS(hevc) {
		t.Fatal("Main10 SPS or keyframe missing")
	}
}
func TestAV1SyntheticReference(t *testing.T) {
	raw := syntheticVideo(t, nil, "-f", "lavfi", "-i", "testsrc2=size=64x64:rate=2", "-frames:v", "2", "-threads", "1", "-c:v", "libaom-av1", "-cpu-used", "8", "-usage", "realtime", "-lag-in-frames", "0", "-f", "ivf", "pipe:1")
	r := bytes.NewReader(raw)
	var ivf av1IVFReader
	var received bytes.Buffer
	received.Write(raw[:32])
	for i := 0; i < 2; i++ {
		data, err := ivf.read(r)
		if err != nil || len(data) == 0 || (i == 0) != av1DecoderReady(data) {
			t.Fatalf("frame %d, bytes=%d, err=%v", i, len(data), err)
		}
		// Exercise fragmentation even for these small synthetic frames.
		packets := (stream.AV1Payloader{}).Payload(96, data)
		var assembler stream.AV1RTPAssembler
		var frame []byte
		for j, packet := range packets {
			var valid bool
			frame, valid = assembler.Append(frame, packet, j == len(packets)-1)
			if !valid {
				t.Fatalf("frame %d, malformed fragment %d", i, j)
			}
		}
		if i == 0 {
			w, h, _, valid := stream.AV1Config(frame)
			if !valid || w != 64 || h != 64 {
				t.Fatalf("invalid AV1 configuration after RTP reassembly: %dx%d", w, h)
			}
		}
		// Rewrap the received OBU in IVF for independent decoder verification.
		var header [12]byte
		binary.LittleEndian.PutUint32(header[:4], uint32(len(frame)))
		binary.LittleEndian.PutUint64(header[4:], uint64(i))
		received.Write(header[:])
		received.Write(frame)
	}
	if r.Len() != 0 {
		t.Fatal("IVF length drift")
	}
	decode := func(input []byte) []byte {
		return syntheticVideo(t, input, "-f", "ivf", "-i", "pipe:0", "-threads", "1",
			"-pix_fmt", "yuv420p", "-f", "rawvideo", "pipe:1")
	}
	before, after := decode(raw), decode(received.Bytes())
	if len(before) != 2*64*64*3/2 || !bytes.Equal(before, after) {
		t.Fatalf("decoded AV1 pixels changed after packetization (%d -> %d bytes)", len(before), len(after))
	}
}
