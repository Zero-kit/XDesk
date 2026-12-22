package viewer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestNativeToolRequests(t *testing.T) {
	requests := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/open-tool" || r.Method != "POST" || r.Header.Get("X-XDesk-IPC-Token") != "fixture" {
			t.Error("missing IPC authentication or route")
		}
		var pkt struct {
			ID   string
			Name string
			Mode string
			PID  int
		}
		if json.NewDecoder(r.Body).Decode(&pkt) != nil || pkt.ID != "device" || pkt.Name != "Office" || pkt.PID != os.Getpid() {
			t.Error("invalid tool payload")
		}
		requests <- pkt.Mode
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

func TestNativeDisplayWindowRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/open-display" || r.Method != "POST" || r.Header.Get("X-XDesk-IPC-Token") != "fixture" {
			t.Error("missing display IPC authentication or route")
		}
		var body struct {
			ID, Name  string
			DisplayID uint32 `json:"display_id"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.ID != "device" || body.Name != "Office" || body.DisplayID != 4294967294 {
			t.Errorf("display payload: %+v", body)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("XDESK_TAURI_IPC", server.URL)
	t.Setenv("XDESK_TAURI_IPC_TOKEN", "fixture")
	s := &Session{cfg: Config{DeviceID: "device", DeviceName: "Office"}}
	if !s.openDesktopWindow("/open-display", map[string]any{"id": s.cfg.DeviceID, "name": s.cfg.DeviceName, "display_id": uint32(4294967294)}) {
		t.Fatal("display window request failed")
	}
}
