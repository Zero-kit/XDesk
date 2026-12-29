package main

import (
	"encoding/json"
	"os"
	"xdesk/server/internal/endpointkey"
	"xdesk/server/internal/relaywire"
)

func main() {
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	const key = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	var request json.RawMessage
	if in.Decode(&request) != nil {
		panic("account request")
	}
	packet, err := endpointkey.SealAccountPairing(key, "interop", request)
	if err != nil {
		panic("account reply")
	}
	out.Encode(packet)
	s, _ := relaywire.New(true)
	out.Encode(s.Hello())
	var b []byte
	if in.Decode(&b) != nil || s.Accept(b, "interop", key) != nil {
		panic("key agreement")
	}
	proof, _ := s.Proof()
	out.Encode(proof)
	if in.Decode(&b) != nil || s.Verify(b) != nil {
		panic("proof")
	}
	if in.Decode(&b) != nil {
		panic("read")
	}
	d, err := s.Open(b)
	if err != nil || string(d) != "\x03hello" {
		panic("open")
	}
	reply, _ := s.Seal([]byte("\x03reply"))
	out.Encode(reply)
	var req json.RawMessage
	if in.Decode(&req) != nil {
		panic("description")
	}
	raw, err := endpointkey.Open(key, "interop", "rtc.offer", req)
	if err != nil || string(raw) != `{"type":"offer","sdp":"test"}` {
		panic("offer")
	}
	answer, err := endpointkey.Seal(key, "interop", "rtc.answer", json.RawMessage(`{"type":"answer","sdp":"paired"}`))
	if err != nil {
		panic("answer")
	}
	out.Encode(answer)
}
