package hostagent

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestWindowsHardwareOnly(t *testing.T) {
	for _, hevc := range []bool{false, true} {
		cs := windowsDXGICandidates(60, 5000, hevc, false, false, false, 0, 0)
		var names []string
		if hevc {
			names = append(names,
				"ddagrab+hevc_amf",
				"ddagrab+hevc_amf_min",
				"ddagrab+hevc_nvenc",
				"ddagrab+hevc_qsv",
			)
		}
		names = append(names,
			"ddagrab+h264_amf",
			"ddagrab+h264_amf_min",
			"ddagrab+h264_nvenc",
			"ddagrab+h264_qsv",
		)
		if hevc {
			names = append(names,
				"ddagrab+hwdownload+hevc_amf",
				"ddagrab+hwdownload+hevc_nvenc",
				"ddagrab+hwdownload+hevc_qsv",
			)
		}
		names = append(names,
			"ddagrab+hwdownload+h264_amf_vbr",
			"ddagrab+hwdownload+h264_amf",
			"ddagrab+hwdownload+h264_nvenc",
			"ddagrab+hwdownload+h264_qsv",
			"ddagrab+hwdownload+h264_mf",
		)
		if len(cs) != len(names) {
			t.Fatal(len(cs))
		}
		for i, c := range cs {
			line := strings.Join(c.args, " ")
			if c.name != names[i] || c.isHEVC != strings.Contains(names[i], "hevc") {
				t.Fatal(c.name)
			}
			enc := strings.TrimSuffix(strings.TrimSuffix(names[i], "_min"), "_vbr")
			enc = enc[strings.LastIndex(enc, "+")+1:]
			for _, key := range []string{"dup_frames=0", "-fps_mode vfr", "-stats_mux_pre pipe:2", "-stats_mux_pre_fmt XDESK-{size}", "-flush_packets 1", "-b:v 5000k", "-c:v " + enc + " "} {
				if !strings.Contains(line, key) {
					t.Errorf("missing %s in %s", key, line)
				}
			}
			for _, key := range []string{"mpdecimate", "libx264"} {
				if strings.Contains(line, key) {
					t.Error(line)
				}
			}
		}
	}
}

func TestWindowsGraphicsCaptureUsesMonitorAndCursorSetting(t *testing.T) {
	for _, showCursor := range []bool{false, true} {
		grab := windowsGraphicsCaptureSource(65539, 120, showCursor, true)
		want := "gfxcapture=hmonitor=65539:max_framerate=120:capture_cursor=0:dup_frames=0"
		if showCursor {
			want = strings.Replace(want, "capture_cursor=0", "capture_cursor=1", 1)
		}
		if grab != want {
			t.Fatalf("capture source = %q, want %q", grab, want)
		}
		candidates := windowsCaptureCandidates(120, 8000, true, true, true, 2, grab)
		if len(candidates) == 0 {
			t.Fatal("no hardware encoders for Windows Graphics Capture")
		}
		for _, candidate := range candidates {
			args := strings.Join(candidate.args, " ")
			if !strings.HasPrefix(candidate.name, "gfxcapture+") ||
				!strings.Contains(args, "-filter_complex "+grab) ||
				(!candidate.isAV1 && !strings.Contains(args, "-stats_mux_pre pipe:2")) ||
				strings.Contains(args, "ddagrab") {
				t.Errorf("%s: %s", candidate.name, args)
			}
		}
	}
}

func TestWindowsGraphicsCaptureWithoutDuplicateFrameOption(t *testing.T) {
	options := parseGraphicsCaptureOptions("hmonitor max_framerate capture_cursor")
	if !options.supported || options.dupFrames {
		t.Fatalf("base gfxcapture options rejected: %+v", options)
	}
	grab := windowsGraphicsCaptureSource(65539, 60, false, options.dupFrames)
	if want := "gfxcapture=hmonitor=65539:max_framerate=60:capture_cursor=0"; grab != want {
		t.Fatalf("capture source = %q, want %q", grab, want)
	}
	if parseGraphicsCaptureOptions("hmonitor max_framerate dup_frames").supported {
		t.Fatal("gfxcapture without cursor control must not be selected")
	}
}

func TestVideoPacket(t *testing.T) {
	data := bytes.Repeat([]byte{3}, 131072)
	src := bytes.NewReader(append(data, 4))
	stats := bufio.NewReader(strings.NewReader("warning " + strings.Repeat("x", 256<<10) + "\nXDESK-131072\r\nXDESK-1\n"))
	for _, want := range [][]byte{data, {4}} {
		got, err := readVideoPacket(stats, src)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal(len(got), err)
		}
	}
	for _, size := range []string{"0", "-1", "33554433", "bad", "2"} {
		if _, err := readVideoPacket(bufio.NewReader(strings.NewReader(packetPrefix+size)), strings.NewReader("x")); err == nil {
			t.Fatal(size)
		}
	}
}

func TestVideoPacketPreservesFFmpegStartupError(t *testing.T) {
	stats := bufio.NewReader(strings.NewReader(
		"[Parsed_gfxcapture_0] Could not create capture session\n" +
			"[out#0/h264] Nothing was written into output file\n"))
	_, err := readVideoPacket(stats, strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "Could not create capture session") {
		t.Fatalf("missing original FFmpeg error: %v", err)
	}
}

func TestAV1QSVDownloadFallback(t *testing.T) {
	for _, candidate := range buildAV1Candidates("60", "5000k", "10000k", "ddagrab") {
		if candidate.name == "ddagrab+hwdownload+av1_qsv" {
			args := strings.Join(candidate.args, " ")
			if !candidate.isAV1 || !strings.Contains(args, "-filter_complex ddagrab,hwdownload,format=bgra,format=nv12 -c:v av1_qsv") ||
				strings.Contains(args, "qsv=qs@d3d") {
				t.Fatalf("unexpected AV1 QSV download path: %s", args)
			}
			return
		}
	}
	t.Fatal("missing AV1 QSV download fallback")
}

func TestFFmpegPacketPipe(t *testing.T) {
	path := os.Getenv("XDESK_TEST_FFMPEG")
	if path == "" {
		t.Skip("set XDESK_TEST_FFMPEG to test muxer framing")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	// Generate large sample packets without requiring a Windows desktop in CI.
	cmd := exec.CommandContext(ctx, path, "-hide_banner", "-nostats", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=duration=1:size=1280x720:rate=6", "-c:v", "libx264", "-tune", "zerolatency", "-force_key_frames", idleKeyframes, "-fps_mode", "vfr", "-stats_mux_pre", "pipe:2", "-stats_mux_pre_fmt", packetPrefix+"{size}", "-flush_packets", "1", "-f", "h264", "pipe:1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stats, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	s := bufio.NewReader(stats)
	for i := 0; i < 6; i++ {
		data, err := readVideoPacket(s, out)
		if err != nil || !bytes.HasPrefix(data, []byte{0, 0, 0, 1}) {
			t.Fatal(i, len(data), err)
		}
	}
	if _, err := readVideoPacket(s, out); err != io.EOF {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
