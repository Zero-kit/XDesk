package capture

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"testing"
	"testing/iotest"

	"xdesk/server/internal/hostagent/capturetest"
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
	raw := capturetest.SyntheticVideo(t, pixels.Bytes(), "-f", "rawvideo", "-s", "64x64", "-pix_fmt", "gbrpf32le", "-i", "pipe:0", "-vf", filter, "-frames:v", "1", "-threads", "1", "-f", "rawvideo", "pipe:1")
	if len(raw) != w*w*3 {
		t.Fatal(len(raw))
	}
	for i, want := range []int{64, 490, 636, 723} {
		got := int(binary.LittleEndian.Uint16(raw[i*w*w/2:]) >> 6)
		if got < want-1 || got > want+1 {
			t.Errorf("PQ[%d]=%d, want %d", i, got, want)
		}
	}
	hevc := capturetest.SyntheticVideo(t, raw, "-f", "rawvideo", "-s", "64x64", "-pix_fmt", "p010le", "-i", "pipe:0", "-frames:v", "1", "-threads", "1", "-c:v", "libx265", "-x265-params", "pools=none:frame-threads=1:log-level=error:bframes=0:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc", "-tune", "zerolatency", "-preset", "ultrafast", "-pix_fmt", "yuv420p10le", "-color_range", "tv", "-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc", "-profile:v", "main10", "-f", "hevc", "pipe:1")
	if !decoderReady(hevc, true) || !stream.HDR10SPS(hevc) {
		t.Fatal("Main10 SPS or keyframe missing")
	}
}
func TestAV1SyntheticReference(t *testing.T) {
	raw := capturetest.SyntheticVideo(t, nil, "-f", "lavfi", "-i", "testsrc2=size=64x64:rate=2", "-frames:v", "2", "-threads", "1", "-c:v", "libaom-av1", "-cpu-used", "8", "-usage", "realtime", "-lag-in-frames", "0", "-f", "ivf", "pipe:1")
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
		return capturetest.SyntheticVideo(t, input, "-f", "ivf", "-i", "pipe:0", "-threads", "1",
			"-pix_fmt", "yuv420p", "-f", "rawvideo", "pipe:1")
	}
	before, after := decode(raw), decode(received.Bytes())
	if len(before) != 2*64*64*3/2 || !bytes.Equal(before, after) {
		t.Fatalf("decoded AV1 pixels changed after packetization (%d -> %d bytes)", len(before), len(after))
	}
}
