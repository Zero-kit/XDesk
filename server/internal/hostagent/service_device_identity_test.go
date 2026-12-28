package hostagent

import (
	"encoding/base64"
	"errors"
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

func testServiceToken(subject, session string) string {
	payload := `{"sub":"` + subject + `","sid":"` + session + `"}`
	return "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
}

func TestServiceBindingSyncPreservesInstalledOptions(t *testing.T) {
	const (
		server = "https://xdesk.test/path"
		oldID  = "dev_00000000000000000000000000000001"
		newID  = "dev_00000000000000000000000000000002"
	)
	settings := filepath.Join(t.TempDir(), "App Data", "host_config.json")
	oldToken, newToken := testServiceToken("user", "old"), testServiceToken("user", "new")
	command := func(token, id string, insecure bool) []string {
		args := []string{"-service-run", "-server", server + "/"}
		if insecure {
			args = append(args, "-insecure-tls")
		}
		return append(args, "-token", token, "-id", id,
			"-name", "-token", "-fps", "120", "-bitrate", "5000", "-launchers", `[{"name":"My Game"}]`,
			"-port-forward-settings", settings, "-allow-terminal", "-disable-files", "-lock-on-disconnect",
			"-auto-virtual-display", "-virtual-display", "-virtual-res", "1920x1080", "-virtual-hz", "120", "-privacy-screen",
		)
	}
	for _, tc := range []struct {
		name, token, id string
		login, insecure bool
	}{
		{"restore scoped device ID", oldToken, newID, false, false},
		{"fresh login", newToken, oldID, true, false},
		{"fresh login and new ID", newToken, newID, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ServiceBinding{Server: server, Token: tc.token, DeviceID: tc.id, SettingsPath: settings, InsecureTLS: tc.insecure, FreshLogin: tc.login}
			args := command(oldToken, oldID, tc.insecure)
			got, err := b.syncArgs(args)
			if err != nil || !slices.Equal(got, command(tc.token, tc.id, tc.insecure)) {
				t.Fatalf("sync failed or changed unrelated flags: %v", err)
			}
			if !slices.Equal(args, command(oldToken, oldID, tc.insecure)) {
				t.Fatal("sync mutated the original command needed for rollback")
			}
			if next, err := b.syncArgs(got); err != nil || next != nil {
				t.Fatalf("unchanged service would restart: %v", err)
			}
		})
	}
}

func TestServiceBindingSyncRequiresMatchingScopeAndCommand(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "host_config.json")
	current := ServiceBinding{
		Server: "https://xdesk.test/base", Token: testServiceToken("user", "new"),
		DeviceID: "dev_00000000000000000000000000000002", SettingsPath: settings, FreshLogin: true,
	}
	installed := []string{
		"-service-run", "-server", current.Server, "-token", testServiceToken("user", "old"),
		"-id", "dev_00000000000000000000000000000001", "-port-forward-settings", settings,
	}
	reject := func(t *testing.T, b ServiceBinding, args []string) {
		t.Helper()
		original := slices.Clone(args)
		if next, err := b.syncArgs(args); !errors.Is(err, errServiceBinding) || next != nil || !slices.Equal(args, original) {
			t.Fatalf("expected confirmation without changes, got error %v", err)
		}
	}
	for name, change := range map[string]func(*ServiceBinding){
		"cached login cannot replace another session": func(b *ServiceBinding) { b.FreshLogin = false },
		"another account":                           func(b *ServiceBinding) { b.Token = testServiceToken("other", "new") },
		"malformed token":                           func(b *ServiceBinding) { b.Token = "invalid" },
		"another server path":                       func(b *ServiceBinding) { b.Server += "/other" },
		"different configuration in same directory": func(b *ServiceBinding) { b.SettingsPath += ".old" },
		"missing device ID":                         func(b *ServiceBinding) { b.DeviceID = "" },
		"enable insecure TLS":                       func(b *ServiceBinding) { b.InsecureTLS = true },
	} {
		t.Run(name, func(t *testing.T) {
			b := current
			change(&b)
			reject(t, b, installed)
		})
	}
	for name, args := range map[string][]string{
		"empty command":           nil,
		"missing service flag":    installed[1:],
		"missing server":          slices.Concat(installed[:1], installed[3:]),
		"missing token":           slices.Concat(installed[:3], installed[5:]),
		"missing settings":        installed[:len(installed)-2],
		"missing ID":              slices.Concat(installed[:5], installed[7:]),
		"invalid installed token": slices.Concat(installed[:4], []string{"invalid"}, installed[5:]),
		"duplicate token":         slices.Concat(installed, []string{"-token", current.Token}),
		"duplicate boolean":       slices.Concat(installed, []string{"-disable-files", "-disable-files"}),
		"missing flag value":      slices.Concat(installed, []string{"-name"}),
		"unrecognized option":     slices.Concat(installed, []string{"-unknown"}),
		"disable insecure TLS":    slices.Concat(installed, []string{"-insecure-tls"}),
	} {
		t.Run(name, func(t *testing.T) { reject(t, current, args) })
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

func TestServiceEncoderSetting(t *testing.T) {
	for _, name := range []string{"auto", "amf", "nvenc", "qsv", "native"} {
		settings := `{"allow_terminal":true,"encoder":"` + name + `","extra":"ignored"}`
		if got := decodeServiceEncoder(strings.NewReader(settings), "fallback"); got != name {
			t.Errorf("encoder=%q, want %q", got, name)
		}
	}
	for _, raw := range []string{`{}`, `{"encoder":2}`, `{"encoder":"native"}{}`, `{"encoder":"-allow-terminal"}`, `{"encoder":"amf"}` + strings.Repeat(" ", 1<<20)} {
		if got := decodeServiceEncoder(strings.NewReader(raw), "native"); got != "native" {
			t.Errorf("invalid config replaced previous encoder with %q", got)
		}
	}
}
