package viewer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNativeToolRequests(t *testing.T) {
	requests := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/open-tool" || r.Method != "POST" || r.Header.Get("X-XDesk-IPC-Token") != "fixture" {
			t.Error("missing IPC authentication or route")
		}
		var pkt map[string]string
		if json.NewDecoder(r.Body).Decode(&pkt) != nil || len(pkt) != 3 || pkt["id"] != "device" || pkt["name"] != "Office" {
			t.Error("invalid tool payload")
		}
		requests <- pkt["mode"]
	}))
	defer server.Close()
	t.Setenv("XDESK_TAURI_IPC", server.URL)
	t.Setenv("XDESK_TAURI_IPC_TOKEN", "fixture")
	s := &Session{cfg: Config{DeviceID: "device", DeviceName: "Office"}}
	for _, mode := range []string{"files", "terminal", "workspace"} {
		s.openTool(mode)
		select {
		case got := <-requests:
			if got != mode {
				t.Fatal(got)
			}
		default:
			t.Fatal("missing request")
		}
	}
	s.openTool("unrecognized")
	if len(requests) != 0 {
		t.Fatal("unexpected tool")
	}
}
