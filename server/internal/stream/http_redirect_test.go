package stream

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAPIClientStopsAtRedirect(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/target", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	response, err := newAPIClient().Get(server.URL + "/start")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("status %d, want original redirect", response.StatusCode)
	}
}

func TestClientIPReadsOnlyTrustedSuffix(t *testing.T) {
	_, cidr, err := net.ParseCIDR("10.0.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	list := trustedProxyConfig{mode: "list", cidrs: []*net.IPNet{cidr}, ips: []net.IP{net.ParseIP("::1")}}
	for _, tc := range []struct {
		peer      string
		cfg       trustedProxyConfig
		forwarded []string
		want      string
	}{
		{"10.0.0.2:9000", list, []string{"198.51.100.1, 203.0.113.4, 10.0.0.3"}, "203.0.113.4"},
		{"[::1]:9000", list, []string{"2001:db8::1", "2001:db8::2, 10.0.0.3"}, "2001:db8::2"},
		{"10.0.0.2:9000", list, []string{"198.51.100.1, invalid, 10.0.0.3"}, "10.0.0.2"},
		{"10.0.0.2:9000", list, nil, "10.0.0.2"},
		{"203.0.113.2:9000", list, []string{"198.51.100.1"}, "203.0.113.2"},
		{"10.0.0.2:9000", trustedProxyConfig{mode: "all"}, []string{"198.51.100.1, 203.0.113.4"}, "203.0.113.4"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Real-IP", "192.0.2.10")
		for _, line := range tc.forwarded {
			r.Header.Add("X-Forwarded-For", line)
		}
		if got := clientIP(r, tc.cfg); got != tc.want {
			t.Errorf("%s %v: got %s, want %s", tc.peer, tc.forwarded, got, tc.want)
		}
	}
}
