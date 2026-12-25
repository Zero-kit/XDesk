package hostagent

import (
	"encoding/base64"
	"flag"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestServiceAccountIdentityPathMatchesDesktop(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "host_config.json")
	token := func(payload string) string {
		return "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
	}
	const server = "https://xdesk.test:8443/base&path"
	user := token(`{"sub":"user_123","ignored":"not used"}`)
	// Digest from JSON.stringify([server, "user_123"]) in the desktop client.
	want := filepath.Join(dir, "local_device_identity-87551a8227fb1e57437b06ca7bcf40feec010af9a915d53c698fd16ab73e373d.json")
	if got := serviceAccountIdentityPath(server+"/", user, settings); got != want {
		t.Fatalf("identity path = %q, want %q", got, want)
	}
	for _, got := range []string{
		serviceAccountIdentityPath(server, token(`{"sub":"user_456"}`), settings),
		serviceAccountIdentityPath("https://other.test", user, settings),
	} {
		if got == "" || got == want {
			t.Fatalf("different account scope resolved to %q", got)
		}
	}
	if got := serviceAccountIdentityPath(server, user, "host_config.json"); got != "" {
		t.Fatalf("relative configuration resolved to %q", got)
	}
	if got := serviceAccountIdentityPath(server, token(`{"name":"user_123"}`), settings); got != "" {
		t.Fatalf("missing subject resolved to %q", got)
	}
}

func TestServiceWorkerUsesScopedDeviceIDAndKeepsOtherFlags(t *testing.T) {
	const scopedID = "dev_b350b3206b2f4642b9f0cc99dd7e2288"
	args := []string{"-server", "https://xdesk.test", "-token", "test-token", "-name", "-id", "-allow-terminal"}
	original := slices.Clone(args)
	for _, tc := range []struct {
		document string
		previous string
		want     string
	}{
		{`{"id":"` + scopedID + `","credential":"unused"}`, "dev_original", scopedID},
		{`{"id":"--allow-terminal"}`, "dev_original", "dev_original"},
		{`{"id":"` + scopedID + `"}` + strings.Repeat(" ", 1024), "dev_original", "dev_original"},
		{`{"id":`, scopedID, scopedID},
	} {
		selected := decodeServiceDeviceID(strings.NewReader(tc.document), tc.previous)
		flags := flag.NewFlagSet("service-worker", flag.ContinueOnError)
		id := flags.String("id", "", "")
		server := flags.String("server", "", "")
		token := flags.String("token", "", "")
		name := flags.String("name", "", "")
		terminal := flags.Bool("allow-terminal", false, "")
		if err := flags.Parse(serviceWorkerDeviceArgs(args, selected)); err != nil {
			t.Fatal(err)
		}
		if *id != tc.want || *server != "https://xdesk.test" || *token != "test-token" || *name != "-id" || !*terminal {
			t.Fatalf("unexpected worker arguments for %q", tc.want)
		}
		if !slices.Equal(args, original) {
			t.Fatal("worker arguments mutated across launches")
		}
	}
}
