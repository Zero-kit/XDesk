package encode

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWindowsHardwareOnly(t *testing.T) {
	for _, hevc := range []bool{false, true} {
		cs := DXGICandidates(60, 5000, hevc, false, false, false, 0, 0)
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
			line := strings.Join(c.Args, " ")
			if c.Name != names[i] || c.HEVC != strings.Contains(names[i], "hevc") {
				t.Fatal(c.Name)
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

func TestAMDRotatedReadbackKeepsDemandModeBeforeRefresh(t *testing.T) {
	base := DXGICandidates(60, 8000, false, false, false, false, 0, 0)
	got := PrioritizeAMDReadback(base)
	if len(got) != len(base)+1 || got[0].Name != amdH264Readback || got[1].Name != amdH264Readback+"_refresh" {
		t.Fatalf("unexpected preferred candidates: %v", got[:2])
	}
	if !strings.Contains(strings.Join(got[0].Args, " "), "dup_frames=0,hwdownload") ||
		!strings.Contains(strings.Join(got[1].Args, " "), "dup_frames=1,hwdownload") {
		t.Fatal("only the refresh retry should duplicate frames")
	}
}

func TestWindowsGraphicsCaptureUsesMonitorAndCursorSetting(t *testing.T) {
	for _, showCursor := range []bool{false, true} {
		grab := GraphicsCaptureSource(65539, 120, showCursor, true)
		want := "gfxcapture=hmonitor=65539:max_framerate=120:capture_cursor=0:dup_frames=0"
		if showCursor {
			want = strings.Replace(want, "capture_cursor=0", "capture_cursor=1", 1)
		}
		if grab != want {
			t.Fatalf("capture source = %q, want %q", grab, want)
		}
		candidates := WindowsCandidates(120, 8000, true, true, true, 2, grab)
		if len(candidates) == 0 {
			t.Fatal("no hardware encoders for Windows Graphics Capture")
		}
		for _, candidate := range candidates {
			args := strings.Join(candidate.Args, " ")
			if !strings.HasPrefix(candidate.Name, "gfxcapture+") ||
				!strings.Contains(args, "-filter_complex "+grab) ||
				(!candidate.AV1 && !strings.Contains(args, "-stats_mux_pre pipe:2")) ||
				strings.Contains(args, "ddagrab") {
				t.Errorf("%s: %s", candidate.Name, args)
			}
		}
	}
}

func TestWindowsGraphicsCaptureWithoutDuplicateFrameOption(t *testing.T) {
	options := ParseGraphicsCaptureOptions("hmonitor max_framerate capture_cursor")
	if !options.Supported || options.DupFrames {
		t.Fatalf("base gfxcapture options rejected: %+v", options)
	}
	grab := GraphicsCaptureSource(65539, 60, false, options.DupFrames)
	if want := "gfxcapture=hmonitor=65539:max_framerate=60:capture_cursor=0"; grab != want {
		t.Fatalf("capture source = %q, want %q", grab, want)
	}
	if ParseGraphicsCaptureOptions("hmonitor max_framerate dup_frames").Supported {
		t.Fatal("gfxcapture without cursor control must not be selected")
	}
}

func TestVideoPacket(t *testing.T) {
	data := bytes.Repeat([]byte{3}, 131072)
	src := bytes.NewReader(append(data, 4))
	stats := bufio.NewReader(strings.NewReader("warning " + strings.Repeat("x", 256<<10) + "\nXDESK-131072\r\nXDESK-1\n"))
	for _, want := range [][]byte{data, {4}} {
		got, err := ReadVideoPacket(stats, src)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal(len(got), err)
		}
	}
	for _, size := range []string{"0", "-1", "33554433", "bad", "2"} {
		if _, err := ReadVideoPacket(bufio.NewReader(strings.NewReader(packetPrefix+size)), strings.NewReader("x")); err == nil {
			t.Fatal(size)
		}
	}
}

func TestVideoPacketPreservesFFmpegStartupError(t *testing.T) {
	stats := bufio.NewReader(strings.NewReader(
		"[Parsed_gfxcapture_0] Could not create capture session\n" +
			"[out#0/h264] Nothing was written into output file\n"))
	_, err := ReadVideoPacket(stats, strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "Could not create capture session") {
		t.Fatalf("missing original FFmpeg error: %v", err)
	}
}

func TestAV1QSVDownloadFallback(t *testing.T) {
	for _, candidate := range buildAV1Candidates("60", "5000k", "10000k", "ddagrab") {
		if candidate.Name == "ddagrab+hwdownload+av1_qsv" {
			args := strings.Join(candidate.Args, " ")
			if !candidate.AV1 || !strings.Contains(args, "-filter_complex ddagrab,hwdownload,format=bgra,format=nv12 -c:v av1_qsv") ||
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
	cmd := exec.CommandContext(ctx, path, "-hide_banner", "-nostats", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=duration=1:size=1280x720:rate=6", "-c:v", "libx264", "-tune", "zerolatency", "-force_key_frames", IdleKeyframes, "-fps_mode", "vfr", "-stats_mux_pre", "pipe:2", "-stats_mux_pre_fmt", packetPrefix+"{size}", "-flush_packets", "1", "-f", "h264", "pipe:1")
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
		data, err := ReadVideoPacket(s, out)
		if err != nil || !bytes.HasPrefix(data, []byte{0, 0, 0, 1}) {
			t.Fatal(i, len(data), err)
		}
	}
	if _, err := ReadVideoPacket(s, out); err != io.EOF {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestAV1FastPathAndFallback(t *testing.T) {
	for _, tc := range []struct {
		prefer    string
		vendor    uint32
		candidate string
	}{
		{"", 0x10de, "ddagrab+av1_nvenc"}, {"auto", 0x8086, "ddagrab+av1_qsv"}, {"nvenc", 0x1002, "ddagrab+av1_nvenc"}, {"", 0x1002, "ddagrab+av1_amf"},
	} {
		var selected []string
		for _, c := range DXGICandidates(60, 5000, true, true, false, false, 0, 0) {
			if c.AV1 && FastAV1Candidate(c.Name, tc.prefer, tc.vendor) {
				selected = append(selected, c.Name)
			}
		}
		if !slices.Equal(selected, []string{tc.candidate}) {
			t.Errorf("prefer=%q vendor=%x: %v", tc.prefer, tc.vendor, selected)
		}
	}
	var failures probeFailures
	now := time.Now()
	failures.Remember("nvenc", now)
	if !failures.Skip("nvenc", now) || failures.Skip("qsv", now) || failures.Skip("nvenc", now.Add(2*time.Minute)) {
		t.Fatal("failed probes must be scoped and expire")
	}
}

func TestGPUPreference(t *testing.T) {
	for pref, id := range map[string]uint32{"amf": 0x1002, "nvenc": 0x10de, "qsv": 0x8086} {
		if !MatchesVendor(pref, id) || MatchesVendor(pref, 0) || !MatchesVendor("auto", id) {
			t.Fatal(pref)
		}
	}
}

func TestGPUCandidatesMatchOutput(t *testing.T) {
	for _, c := range DXGICandidates(60, 5000, true, false, false, false, 2, 1) {
		line := strings.Join(c.Args, " ")
		if !strings.Contains(line, "ddagrab=output_idx=1:") || (!strings.Contains(line, "d3d11va=d3d:2 ") && !strings.Contains(line, "d3d11va=dx:2 ")) {
			t.Fatal(line)
		}
	}
}

func TestWindowsAV1CandidatesEmitIVF(t *testing.T) {
	count := 0
	for _, cand := range DXGICandidates(60, 5000, false, true, false, false, 2, 1) {
		if !cand.AV1 {
			continue
		}
		count++
		args := strings.Join(cand.Args, " ")
		if strings.Contains(args, "-stats_mux_pre") || !strings.Contains(args, "-f ivf pipe:1") || !strings.Contains(args, "-bf 0") || !strings.Contains(args, "-flush_packets 1") {
			t.Error(args)
		}
	}
	if count < 3 {
		t.Fatal("missing AV1 hardware candidates")
	}
}

func TestAMDVPPKeepsReadbackAndRateControls(t *testing.T) {
	for _, base := range [][]Candidate{
		PrioritizeAMDReadback(DXGICandidates(60, 8000, false, false, false, false, 2, 3)),
		WindowsCandidates(60, 8000, false, false, false, 2, GraphicsCaptureSource(65539, 60, false, true)),
	} {
		got := WithAMDVideoProcessor(base)
		if len(got) != len(base)+1 || !strings.Contains(got[0].Name, "+vpp_amf+") {
			t.Fatal("missing VPP candidate")
		}
		args := strings.Join(RateArgs(got[0].Args, 4000), " ")
		for _, want := range []string{"d3d11va=dx:2", "dup_frames=0,vpp_amf=format=nv12:color_profile=bt709,format=amf", "range=limited:colorspace=bt709:color_primaries=bt709:color_trc=bt709", "-c:v h264_amf", "-b:v 4000k", "-stats_mux_pre_fmt XDESK-{size}"} {
			if !strings.Contains(args, want) {
				t.Errorf("missing %s in %s", want, args)
			}
		}
		if strings.Contains(args, "hwdownload") {
			t.Fatal("unexpected CPU readback")
		}
		for i, old := range base {
			if got[i+1].Name != old.Name || !slices.Equal(got[i+1].Args, old.Args) || strings.Contains(strings.Join(old.Args, " "), "vpp_amf") {
				t.Fatal("fallback changed")
			}
		}
	}
}
