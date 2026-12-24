package portforward

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDisableAcknowledgedWithInvalidSavedAllowlist(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "host_config.json")
	config := configFile{Revision: 1, RemoteAllowed: true, Settings: Settings{Enabled: true}}
	save := func() {
		t.Helper()
		data, err := json.Marshal(config)
		if err == nil {
			err = writeFile(path, data)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	save()
	host := WatchSettings(ctx, path)
	session, err := host.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	config.Revision++
	config.Settings = Settings{Enabled: false, Addresses: "custom", CIDRs: "invalid", Ports: "invalid"}
	save()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if raw, err := os.ReadFile(path + ".port-forward-applied"); err == nil {
			var ack appliedSettings
			if json.Unmarshal(raw, &ack) == nil && ack.Revision == config.Revision {
				if ack.Error != "" || ack.Settings.Enabled {
					t.Fatalf("disable was not acknowledged: %+v", ack)
				}
				break
			}
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("host did not acknowledge disable")
		}
	}
	select {
	case <-session.Done():
	default:
		t.Fatal("acknowledgement preceded session revocation")
	}
	if _, err := host.Begin(ctx); !errors.Is(err, ErrDisabled) {
		t.Fatalf("start after acknowledged disable: %v", err)
	}
}
