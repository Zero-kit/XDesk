package signaling

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHeartbeatStatusDistinguishesClearedCodecs(t *testing.T) {
	empty := ""
	if heartbeatStatus(Message{}, "") == heartbeatStatus(Message{Codecs: &empty}, "") {
		t.Fatal("clearing codecs must trigger a device update")
	}
}

func TestOptionalMetrics(t *testing.T) {
	var msg Message
	if err := json.Unmarshal([]byte(`{"cpu_percent":0}`), &msg); err != nil {
		t.Fatal(err)
	}
	h := NewHub(nil, nil)
	h.metrics["u:d"] = HostMetrics{CPUPercent: validPercent(msg.CPUPercent), MemPercent: validPercent(msg.MemPercent), sampledAt: time.Now()}
	cpu, mem := h.GetHostMetrics("u", "d")
	if cpu == nil || *cpu != 0 || mem != nil {
		t.Fatal("zero and missing conflated")
	}
	b, err := json.Marshal(Message{CPUPercent: cpu, MemPercent: mem})
	if err != nil || !strings.Contains(string(b), `"cpu_percent":0`) || strings.Contains(string(b), "mem_percent") {
		t.Fatal(string(b), err)
	}
	invalid := 101
	if validPercent(&invalid) != nil {
		t.Fatal("accepted impossible value")
	}
	h.metrics["u:d"] = HostMetrics{CPUPercent: cpu, sampledAt: time.Now().Add(-time.Minute)}
	if cpu, _ = h.GetHostMetrics("u", "d"); cpu != nil {
		t.Fatal("stale CPU reading")
	}
}
