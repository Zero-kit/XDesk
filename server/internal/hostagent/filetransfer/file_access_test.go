package filetransfer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xdesk/server/internal/hostagent/controlwire"
)

func TestFileCommandsDenyMissingConsole(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "keep")
	if err := os.WriteFile(keep, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	replies := make(chan []byte, 8)
	ps := New(t.Context(), true, Channel{
		Reply: func(raw []byte) { replies <- raw },
		Send:  func(ctx context.Context, raw []byte, binary bool) bool { replies <- raw; return true },
		Audit: func(string) {},
	})
	ps.fileRecv.access.acquire = func() (fileScope, error) { return fileScope{}, errNoFileUser }
	for command, reply := range map[string]string{
		"fs.list": "fs.list.res", "fs.mkdir": "fs.mkdir.res", "fs.rename": "fs.op.res",
		"fs.delete": "fs.op.res", "fs.get": "fs.file.ack", "file.start": "file.ack",
	} {
		raw, _ := json.Marshal(map[string]any{
			"type": command, "id": "upload", "dir": dir, "path": keep,
			"name": "forbidden", "new_name": "renamed", "size": 1, "chunks": 1, "sha256": strings.Repeat("a", 64),
		})
		var packet controlwire.Files
		if err := json.Unmarshal(raw, &packet); err != nil {
			t.Fatal(err)
		}
		if run := ps.Command(command, "upload", &packet); run != nil {
			go run()
		}
		select {
		case pkt := <-replies:
			var result struct {
				Type string
				Code string `json:"error_code"`
				OK   bool
			}
			if json.Unmarshal(pkt, &result) != nil || result.Type != reply || result.OK || result.Code != "no_console_user" {
				t.Fatalf("%s: unexpected denial %q", command, pkt)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no response to %s", command)
		}
	}
	items, err := os.ReadDir(dir)
	if err != nil || len(items) != 1 || items[0].Name() != "keep" {
		t.Fatalf("unexpected filesystem change %v %v", items, err)
	}
}

func TestFileUploadBoundToOneLogon(t *testing.T) {
	for _, action := range []string{"cancel", "chunk"} {
		t.Run(action, func(t *testing.T) {
			var receiver fileReceiver
			defer receiver.close()
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			sha := strings.Repeat("a", 64)
			logon := "first"
			released := 0
			receiver.access.acquire = func() (fileScope, error) {
				return fileScope{logon: logon, home: dir, release: func() { released++ }}, nil
			}
			if err := receiver.start("upload", "test.bin", "", fsChunkBytes+1, 2, 0, sha); err != nil {
				t.Fatal(err)
			}
			path := receiver.tmpPath
			if filepath.Dir(path) != filepath.Join(dir, "Downloads", "XDesk") {
				t.Fatalf("wrong profile %s", path)
			}
			if done, _, err := receiver.addChunk("upload", 0, make([]byte, fsChunkBytes)); err != nil || done {
				t.Fatalf("first chunk: %v", err)
			}
			logon = "second"
			if offset := receiver.probe("test.bin", "", fsChunkBytes+1, sha); offset != 0 {
				t.Fatal("disclosed prior partial upload")
			}
			if action == "cancel" {
				receiver.cancel("upload")
			} else if done, _, err := receiver.addChunk("upload", 1, []byte("!")); !done || !errors.Is(err, errNoFileUser) {
				t.Fatalf("cross-logon write: %v", err)
			}
			stat, err := os.Stat(path)
			if err != nil || stat.Size() != fsChunkBytes || receiver.file != nil || released != 4 {
				t.Fatalf("partial changed or scope leaked: %v releases %d", err, released)
			}
		})
	}
}

func TestFileScopeStopsDownloadAfterLogoff(t *testing.T) {
	s := fileScope{current: func() bool { return false }}
	ctx, stop := s.watch(t.Context())
	defer stop()
	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatal(ctx.Err())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("download continued after logout")
	}
}
