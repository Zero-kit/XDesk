package main

import (
	"encoding/json"
	"os"
	"xdesk/server/internal/relaywire"
)

func main() {
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	s, _ := relaywire.New(true)
	out.Encode(s.Hello())
	var b []byte
	if in.Decode(&b) != nil || s.Accept(b, "interop", "") != nil {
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
}
