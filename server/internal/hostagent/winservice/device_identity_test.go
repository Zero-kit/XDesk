package winservice

import (
	"encoding/base64"
	"errors"
	"flag"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"xdesk/server/internal/endpointkey"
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
	if got := serviceAccountIdentityPath("HTTPS://XDesk.Test:8443/base&path/", user, settings); got != want {
		t.Fatalf("mixed-case URL resolved to %q, want %q", got, want)
	}
	for _, got := range []string{
		serviceAccountIdentityPath(server, token(`{"sub":"user_456"}`), settings),
		serviceAccountIdentityPath("https://other.test", user, settings),
		serviceAccountIdentityPath("https://xdesk.test:8443/Base&path", user, settings),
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
	credentials := map[string]string{"old-reference": oldToken, "new-reference": newToken}
	read := func(ref string) (string, bool, error) { return credentials[ref], false, nil }
	store := func(token string) (string, error) {
		for ref, value := range credentials {
			if token == value {
				return ref, nil
			}
		}
		return "", errors.New("unexpected credential")
	}
	command := func(token, id string, pin string) []string {
		args := []string{"-service-run", "-server", server + "/"}
		if pin != "" {
			args = append(args, "-server-cert-sha256", pin)
		}
		return append(args, "-token", token, "-id", id,
			"-name", "-token", "-fps", "120", "-bitrate", "5000", "-launchers", `[{"name":"My Game"}]`,
			"-port-forward-settings", settings, "-allow-terminal", "-disable-files", "-lock-on-disconnect",
			"-auto-virtual-display", "-virtual-display", "-virtual-res", "1920x1080", "-virtual-hz", "120", "-privacy-screen",
		)
	}
	for _, tc := range []struct {
		name, token, id string
		login           bool
		pin             string
	}{
		{"migrate unchanged legacy account", oldToken, oldID, false, ""},
		{"restore scoped device ID", oldToken, newID, false, ""},
		{"fresh login", newToken, oldID, true, ""},
		{"fresh login and new ID", newToken, newID, true, strings.Repeat("ab", 32)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := Binding{AccountAccess: true, Server: server, Token: tc.token, DeviceID: tc.id, SettingsPath: settings, ServerPin: tc.pin, FreshLogin: tc.login}
			args := command(oldToken, oldID, tc.pin)
			got, err := b.syncArgs(args, read, store)
			want := append(command(tc.token, tc.id, tc.pin), "-account-access")
			want[2] = server
			index := slices.Index(want, "-token")
			wantRef, _ := store(tc.token)
			want[index], want[index+1] = "-service-credential", wantRef
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("sync failed or changed unrelated flags: %v", err)
			}
			if slices.Contains(got, oldToken) || slices.Contains(got, newToken) {
				t.Fatal("service command contains a token")
			}
			if !slices.Equal(args, command(oldToken, oldID, tc.pin)) {
				t.Fatal("sync mutated the original command needed for rollback")
			}
			if next, err := b.syncArgs(got, read, store); err != nil || next != nil {
				t.Fatalf("unchanged service would restart: %v", err)
			}
		})
	}
}

func TestServiceBindingSyncRequiresMatchingScopeAndCommand(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "host_config.json")
	current := Binding{
		AccountAccess: true,
		Server:        "https://xdesk.test/base", Token: testServiceToken("user", "new"),
		DeviceID: "dev_00000000000000000000000000000002", SettingsPath: settings, FreshLogin: true,
	}
	installed := []string{
		"-service-run", "-server", current.Server, "-token", testServiceToken("user", "old"),
		"-id", "dev_00000000000000000000000000000001", "-port-forward-settings", settings,
	}
	reject := func(t *testing.T, b Binding, args []string) {
		t.Helper()
		original := slices.Clone(args)
		unexpected := func(string) (string, error) { t.Fatal("unexpected credential I/O"); return "", nil }
		read := func(ref string) (string, bool, error) { value, err := unexpected(ref); return value, false, err }
		if next, err := b.syncArgs(args, read, unexpected); !errors.Is(err, errServiceBinding) || next != nil || !slices.Equal(args, original) {
			t.Fatalf("expected confirmation without changes, got error %v", err)
		}
	}
	for name, change := range map[string]func(*Binding){
		"no local approval":                           func(b *Binding) { b.AccountAccess = false },
		"cached login cannot replace another session": func(b *Binding) { b.FreshLogin = false },
		"another account":                             func(b *Binding) { b.Token = testServiceToken("other", "new") },
		"malformed token":                             func(b *Binding) { b.Token = "invalid" },
		"another server path":                         func(b *Binding) { b.Server += "/other" },
		"different configuration in same directory":   func(b *Binding) { b.SettingsPath += ".old" },
		"missing device ID":                           func(b *Binding) { b.DeviceID = "" },
		"change server pin":                           func(b *Binding) { b.ServerPin = "changed" },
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
		"legacy unverified TLS":   slices.Concat(installed, []string{"-insecure-tls"}),
	} {
		t.Run(name, func(t *testing.T) { reject(t, current, args) })
	}
}

func TestServiceBindingSyncAcceptsEquivalentHostCase(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "host_config.json")
	token := testServiceToken("user", "session")
	binding := Binding{AccountAccess: true, Server: "https://desk.example.com/Path", Token: token, SettingsPath: settings, DeviceID: "dev_new"}
	installed := []string{
		"-service-run", "-server", "HTTPS://Desk.Example.com/Path/", "-service-credential", "existing",
		"-id", "dev_old", "-port-forward-settings", settings,
	}
	got, err := binding.syncArgs(installed, func(string) (string, bool, error) { return token, false, nil }, func(string) (string, error) {
		t.Fatal("unchanged credential was rewritten")
		return "", nil
	})
	want := slices.Concat(installed, []string{"-account-access"})
	want[2] = binding.Server
	want[6] = binding.DeviceID
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("equivalent URL did not keep its installed options: %v", err)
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

func TestServiceBindingUpgradesPlaintextCredentialFile(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "host_config.json")
	token := testServiceToken("user", "session")
	binding := Binding{AccountAccess: true, Server: "https://desk.example.com", Token: token, DeviceID: "dev_same", SettingsPath: settings}
	args := []string{"-service-run", "-server", binding.Server, "-service-credential", "old",
		"-id", binding.DeviceID, "-port-forward-settings", settings}
	next, err := binding.syncArgs(args, func(ref string) (string, bool, error) {
		if ref != "old" {
			t.Fatal("wrong source reference")
		}
		return token, true, nil
	}, func(value string) (string, error) {
		if value != token {
			t.Fatal("unexpected credential changed during migration")
		}
		return "sealed", nil
	})
	if err != nil || len(next) != len(args)+1 || next[4] != "sealed" || args[4] != "old" {
		t.Fatalf("unchanged legacy binding was not migrated: %v", err)
	}
	changed := binding
	changed.Token = testServiceToken("other", "session")
	_, err = changed.syncArgs(args, func(string) (string, bool, error) { return token, true, nil }, func(string) (string, error) {
		t.Fatal("migration changed the account")
		return "", nil
	})
	if !errors.Is(err, errServiceBinding) {
		t.Fatalf("cross-account migration: %v", err)
	}
}

func TestServiceRestoreOnlyReplacesLoginForSameScopedDevice(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "host_config.json")
	old := testServiceToken("owner", "old")
	scoped := "xdh1." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"owner","device":"dev_same","grant":"hostgrant_new"}`)) + ".fixture"
	binding := Binding{AccountAccess: true, Server: "https://desk.example.com", Token: scoped, DeviceID: "dev_same", SettingsPath: settings}
	args := []string{"-service-run", "-server", binding.Server, "-service-credential", "old", "-id", binding.DeviceID, "-port-forward-settings", settings}
	read := func(string) (string, bool, error) { return old, false, nil }
	store := func(value string) (string, error) {
		if value != scoped {
			t.Fatal("account token persisted")
		}
		return "new-ref", nil
	}
	next, err := binding.syncArgs(args, read, store)
	if err != nil || next[4] != "new-ref" || next[6] != binding.DeviceID {
		t.Fatal("same device restore failed")
	}
	args[6] = "dev_other"
	if _, err = binding.syncArgs(args, read, store); !errors.Is(err, errServiceBinding) {
		t.Fatal("restore changed device")
	}
	args[6] = "dev_same"
	old = testServiceToken("other", "other")
	if _, err = binding.syncArgs(args, read, store); !errors.Is(err, errServiceBinding) {
		t.Fatal("restore changed account")
	}
}

func TestServiceKeyRotationUsesProtectedReference(t *testing.T) {
	const key = "xdp1_AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	b := Binding{AccountAccess: true, Server: "https://desk.example.com", Token: testServiceToken("owner", "s"), DeviceID: "dev_same", SettingsPath: filepath.Join(t.TempDir(), "host_config.json"), EndpointKey: key}
	args := []string{"-service-run", "-server", b.Server, "-service-credential", "ref", "-id", b.DeviceID, "-port-forward-settings", b.SettingsPath}
	stored := b.Token
	read := func(string) (string, bool, error) { return stored, false, nil }
	store := func(value string) (string, error) { stored = value; return "protected", nil }
	next, err := b.syncArgs(args, read, store)
	token, got := SplitCredential(stored)
	if err != nil || token != b.Token || got != key || len(next) != len(args)+1 || next[4] != "protected" {
		t.Fatal("pairing upgrade failed")
	}
	for _, v := range next {
		if v == key || v == stored {
			t.Fatal("secret in process arguments")
		}
	}
	if next, err = b.syncArgs(next, read, store); err != nil || next != nil {
		t.Fatal("unchanged key caused service restart")
	}
}

func TestServiceWaitsForAccountApproval(t *testing.T) {
	grant := "xdh1." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"owner","device":"dev_same","grant":"hostgrant_new"}`)) + ".fixture"
	b := Binding{
		Server: "https://desk.test", Token: grant, DeviceID: "dev_same", SettingsPath: filepath.Join(t.TempDir(), "host_config.json"),
		EndpointKey: endpointkey.Generate(), AccountAccess: true,
	}
	if b.workerCredential("protected") != "protected" {
		t.Fatal("approved service did not start")
	}
	if b.workerCredential("") != "" {
		t.Fatal("unprotected credential accepted")
	}
	for name, change := range map[string]func(*Binding){
		"manual key without approval": func(b *Binding) { b.AccountAccess = false },
		"old login":                   func(b *Binding) { b.Token = testServiceToken("owner", "legacy") },
		"missing host settings":       func(b *Binding) { b.SettingsPath = "" },
		"missing device key":          func(b *Binding) { b.EndpointKey = "" },
		"invalid device key":          func(b *Binding) { b.EndpointKey = "invalid" },
		"another device":              func(b *Binding) { b.DeviceID = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := b
			change(&changed)
			if changed.workerCredential("protected") != "" {
				t.Fatal("service would spawn worker before desktop sync")
			}
		})
	}
}

func TestServiceAccountAccessSync(t *testing.T) {
	grant := "xdh1." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"owner","device":"desktop","grant":"hostgrant_current"}`)) + ".fixture"
	b := Binding{Server: "https://desk.test", Token: grant, DeviceID: "desktop", SettingsPath: filepath.Join(t.TempDir(), "host_config.json"), EndpointKey: endpointkey.Generate(), AccountAccess: true}
	stored := packServiceCredential(grant, b.EndpointKey)
	read := func(string) (string, bool, error) { return stored, false, nil }
	original := []string{"-service-run", "-server", b.Server, "-service-credential", "ref", "-id", b.DeviceID, "-port-forward-settings", b.SettingsPath, "-name", "-account-access", "-disable-files"}
	if next, err := b.syncArgs(original, read, nil); !errors.Is(err, errServiceBinding) || next != nil {
		t.Fatal("manual key migrated to automatic access")
	}
	b.EndpointKey = endpointkey.Generate()
	write := func(value string) (string, error) { stored = value; return "account-ref", nil }
	enabled, err := b.syncArgs(original, read, write)
	want := slices.Concat(original, []string{"-account-access"})
	want[4] = "account-ref"
	if err != nil || !slices.Equal(enabled, want) || stored != packServiceCredential(grant, b.EndpointKey) {
		t.Fatal("failed to replace manual credential with approved device credential")
	}
	if retry, err := b.syncArgs(enabled, read, nil); err != nil || retry != nil {
		t.Fatal("unchanged service restarted")
	}
	b.AccountAccess = false
	if next, err := b.syncArgs(enabled, read, nil); !errors.Is(err, errServiceBinding) || next != nil {
		t.Fatal("service downgraded to manual access")
	}
}
