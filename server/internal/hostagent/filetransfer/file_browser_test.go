package filetransfer

import (
	"slices"
	"testing"
)

func TestSortRemoteEntries(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []remoteFSEntry
		want  []string
	}{
		{"lowercase", []remoteFSEntry{{Name: "b"}, {Name: "a"}, {Name: "z", IsDir: true}}, []string{"z", "a", "b"}},
		{"mixed", []remoteFSEntry{
			{Name: "data"}, {Name: "zoo", IsDir: true}, {Name: "b"}, {Name: "B"},
			{Name: "ä"}, {Name: "Ä"}, {Name: "文A"}, {Name: "A", IsDir: true},
		}, []string{"A", "zoo", "B", "b", "data", "Ä", "ä", "文A"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := range tc.items {
				tc.items[i].Path = "/" + tc.items[i].Name
			}
			sortRemoteEntries(tc.items)
			var names []string
			for _, entry := range tc.items {
				if entry.Path != "/"+entry.Name {
					t.Fatalf("path changed for %q: %q", entry.Name, entry.Path)
				}
				names = append(names, entry.Name)
			}
			if !slices.Equal(names, tc.want) {
				t.Fatalf("got %v, want %v", names, tc.want)
			}
		})
	}
}
