package stream

import (
	"testing"
)

func TestSocketURLs(t *testing.T) {
	if got := HostSignalURL("https://desk.test/base/", "a&b"); got != "wss://desk.test/base/ws?role=host&account_access=1&device_id=a%26b" {
		t.Fatal(got)
	}
	if got := ControllerSignalURL("http://[::1]:8080"); got != "ws://[::1]:8080/ws?role=controller" {
		t.Fatal(got)
	}
	if got := RelayURL("https://desk.test", "a/b", "host"); got != "wss://desk.test/ws/relay?session_id=a%2Fb&role=host" {
		t.Fatal(got)
	}
}
