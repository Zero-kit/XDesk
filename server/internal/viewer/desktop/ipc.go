// Package desktop owns the native viewer's local settings and desktop-shell IPC.
package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"time"
)

func endpoint() (base, token string) {
	base, token = os.Getenv("XDESK_TAURI_IPC"), os.Getenv("XDESK_TAURI_IPC_TOKEN")
	u, err := url.Parse(base)
	if err != nil || token == "" || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", ""
	}
	return base, token
}

func Available() bool {
	base, _ := endpoint()
	return base != ""
}

var client = &http.Client{
	Timeout:       5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport:     &http.Transport{},
}

func request(ctx context.Context, path string, payload map[string]any) (*http.Response, error) {
	base, token := endpoint()
	if base == "" {
		return nil, errors.New("desktop IPC unavailable")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-XDesk-IPC-Token", token)
	return client.Do(req)
}

func WindowRequest(path string, payload map[string]any) int {
	switch path {
	case "/display-window-open", "/open-display", "/open-tool":
	default:
		return 0
	}
	resp, err := request(context.Background(), path, payload)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	return resp.StatusCode
}
