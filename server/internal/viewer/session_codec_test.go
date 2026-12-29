package viewer

import (
	"slices"
	"strings"
	"testing"

	"github.com/pion/webrtc/v4"
)

func TestRTCVideoCodecsKeepsRTXByAssociatedPayload(t *testing.T) {
	codec := func(pt webrtc.PayloadType, mime, fmtp string) webrtc.RTPCodecParameters {
		return webrtc.RTPCodecParameters{
			PayloadType:        pt,
			RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: mime, ClockRate: 90000, SDPFmtpLine: fmtp},
		}
	}
	s := NewSession(Config{Codec: "h264"}, Callbacks{})
	base := codec(96, webrtc.MimeTypeH264, "")
	rtx := codec(97, webrtc.MimeTypeRTX, "rtx-time=3000; apt = 96")
	available := []webrtc.RTPCodecParameters{
		rtx, base, codec(98, webrtc.MimeTypeH265, ""),
		codec(99, webrtc.MimeTypeRTX, "apt=98;rtx-time=3000"),
		codec(100, webrtc.MimeTypeRTX, "apt=97"),
		codec(101, webrtc.MimeTypeRTX, "apt=96;apt=98"),
		codec(102, webrtc.MimeTypeRTX, "apt=128"),
		codec(103, webrtc.MimeTypeRTX, "rtx-time=3000"),
		codec(104, webrtc.MimeTypeRTX, "apt=96z"),
	}
	got := s.rtcVideoCodecs(available)
	if len(got) != 2 || !slices.EqualFunc(got, []webrtc.RTPCodecParameters{rtx, base},
		func(a, b webrtc.RTPCodecParameters) bool {
			return a.PayloadType == b.PayloadType && a.SDPFmtpLine == b.SDPFmtpLine
		}) {
		t.Fatalf("unexpected filtered codecs: %+v", got)
	}

	rtx.SDPFmtpLine = "apt=96;rtx-time=3000"
	var media webrtc.MediaEngine
	for _, c := range []webrtc.RTPCodecParameters{base, rtx} {
		if err := media.RegisterCodec(c, webrtc.RTPCodecTypeVideo); err != nil {
			t.Fatal(err)
		}
	}
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(&media)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	video, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{
		Direction: webrtc.RTPTransceiverDirectionRecvonly,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := video.SetCodecPreferences(s.rtcVideoCodecs(video.Receiver().GetParameters().Codecs)); err != nil {
		t.Fatal(err)
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(offer.SDP, "a=fmtp:97 apt=96;rtx-time=3000\r\n") {
		t.Fatal("SDP offer omitted RTX parameters")
	}
}
