package portforward

import (
	"path/filepath"
	"testing"
)

func TestLocalOptionsRemainIndependentAcrossControllers(t *testing.T) {
	cloud := Rule{Protocol: ProtocolTCP, ID: "rule", Device: "host", LocalPort: 5432, TargetPort: 5432, ListenAllIPv4: true}
	dir := t.TempDir()
	open := func(file string) *localTemplates {
		controller := NewController(nil, NewDialer("http://127.0.0.1", "test", func(string) string { return "" }), func([]Rule) error {
			t.Fatal("cloud options used the controller persistence callback")
			return nil
		})
		local, err := openLocalTemplates(filepath.Join(dir, file), controller)
		if err != nil {
			t.Fatal(err)
		}
		return local
	}
	a, b := open("a.runtime"), open("b.runtime")
	for _, local := range []*localTemplates{a, b} {
		if err := local.apply(1, []Rule{cloud}); err != nil {
			t.Fatal(err)
		}
	}
	port := uint16(15432)
	if err := a.configure(cloud.ID, localForwardOptions{ListenAllIPv4: true, LocalPortOverride: &port}); err != nil {
		t.Fatal(err)
	}
	first, second := a.status()[0], b.status()[0]
	if !first.ListenAllIPv4 || first.LocalPort != port || first.TemplateLocalPort != cloud.LocalPort {
		t.Fatalf("local override not applied: %+v", first)
	}
	if second.ListenAllIPv4 || second.LocalPort != cloud.LocalPort || second.Listening || second.LocalPortOverride != nil {
		t.Fatalf("new cloud template inherited another controller's settings: %+v", second)
	}
	if second.TargetHost != "127.0.0.1" {
		t.Fatalf("empty cloud target did not resolve to loopback: %+v", second)
	}
	restarted := open("a.runtime")
	next := cloud
	next.LocalPort = 5433
	if err := restarted.apply(2, []Rule{next}); err != nil {
		t.Fatal(err)
	}
	if status := restarted.status()[0]; status.Listening || status.LocalPort != port || !status.ListenAllIPv4 || status.TemplateLocalPort != next.LocalPort {
		t.Fatalf("restart lost override or started a listener: %+v", status)
	}
	if err := restarted.apply(3, []Rule{}); err != nil {
		t.Fatal(err)
	}
	restarted = open("a.runtime")
	if err := restarted.apply(2, []Rule{}); err != nil {
		t.Fatalf("current server snapshot was rejected after restart: %v", err)
	}
	if len(restarted.status()) != 0 || len(restarted.state.Rules) != 0 {
		t.Fatal("deleted rule or its local runtime was restored")
	}
	if response, handled := localCommand(open("new.runtime"), command{Action: "enable", ID: cloud.ID}); !handled || response.Error != ErrTemplateChanged.Error() {
		t.Fatalf("an enable without a confirmed snapshot was accepted: %+v", response)
	}
}
