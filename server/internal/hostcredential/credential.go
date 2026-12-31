// Package hostcredential exchanges a short-lived sign-in for a device grant.
package hostcredential

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"xdesk/server/internal/stream"
)

// ForDevice detects local configuration mistakes before a process is launched.
// Only the server can authenticate the MAC and check the live grant.
func ForDevice(token, id string) bool {
	return DeviceOwner(token, id) != ""
}

// DeviceOwner selects local settings only. Authentication is performed by the server.
func DeviceOwner(token, id string) string {
	fields := strings.Split(token, ".")
	if len(fields) != 3 || fields[0] != "xdh1" || fields[2] == "" || id == "" {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(fields[1])
	var c struct {
		User   string `json:"sub"`
		Device string `json:"device"`
		Grant  string `json:"grant"`
	}
	if err != nil || json.Unmarshal(raw, &c) != nil || c.Device != id || !strings.HasPrefix(c.Grant, "hostgrant_") {
		return ""
	}
	return c.User
}

type HTTPError struct {
	Status     int
	RetryAfter time.Duration
}

func (e *HTTPError) Error() string { return fmt.Sprintf("device enrollment HTTP %d", e.Status) }

func Exchange(ctx context.Context, server, device, login string) (string, error) {
	if login == "" || device == "" || device == "." || device == ".." || strings.HasPrefix(login, "xdh1.") {
		return "", errors.New("invalid device enrollment")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(server, "/")+"/api/devices/"+url.PathEscape(device)+"/host-credential", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+login)
	resp, err := stream.APIClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &HTTPError{Status: resp.StatusCode, RetryAfter: stream.RetryAfter(resp)}
	}
	var reply struct {
		Token string `json:"token"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&reply); err != nil || !ForDevice(reply.Token, device) {
		return "", errors.New("missing or mismatched device credential")
	}
	return reply.Token, nil
}
