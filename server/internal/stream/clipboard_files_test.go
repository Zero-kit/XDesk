package stream

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClipboardOfferReleasesOnlySelectedFilesOnAuthorizedRequest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "visible.txt")
	if err := os.WriteFile(path, []byte("user-selected data"), 0600); err != nil {
		t.Fatal(err)
	}
	selection, offer, err := NewClipboardFiles([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	defer selection.Close()
	raw, err := json.Marshal(offer)
	if err != nil || !offer.Valid() || !IsFileControl(raw) || strings.Contains(string(raw), dir) {
		t.Fatalf("unexpected offer %s: %v", raw, err)
	}
	request := ClipboardFileRequest{Type: ClipboardFilesRequestType, ID: offer.ID, IDs: []string{offer.Files[0].ID}}
	if _, err := selection.Take(request, false); err == nil {
		t.Fatal("read despite permission gate")
	}
	request.IDs = append(request.IDs, "../../other.txt")
	if _, err := selection.Take(request, true); err == nil {
		t.Fatal("accepted a peer-supplied filesystem path")
	}
	request.IDs = request.IDs[:1]
	readers, err := selection.Take(request, true)
	if err != nil || len(readers) != 1 {
		t.Fatalf("take authorized offer: %v", err)
	}
	defer readers[0].Close()
	data, err := io.ReadAll(readers[0])
	if err != nil || string(data) != "user-selected data" {
		t.Fatalf("got %q: %v", data, err)
	}
	if _, err := selection.Take(request, true); err == nil {
		t.Fatal("accepted replay of a consumed request")
	}
}
