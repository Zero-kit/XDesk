package stream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"xdesk/server/internal/endpointkey"
)

var (
	ErrAccountSessionExpired = errors.New("sign in again to connect")
	ErrAccountAccessDenied   = errors.New("this account cannot control the device")
	ErrAccountHostOffline    = errors.New("target device is offline")
)

// RequestAccountKey gets authorization from an online host using the signed-in
// account. APIClient applies the same certificate pin and redirect policy as
// the rest of the native client.
func RequestAccountKey(ctx context.Context, server, token, deviceID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if strings.TrimSpace(token) == "" || strings.TrimSpace(deviceID) == "" || deviceID == "." || deviceID == ".." {
		return "", errors.New("login and target device required")
	}
	u, err := url.Parse(server)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("invalid server URL")
	}
	endpoint := strings.TrimRight(u.String(), "/") + "/api/devices/" + url.PathEscape(deviceID) + "/account-pairing"
	return endpointkey.ReceiveAccountKey(deviceID, func(body json.RawMessage) (json.RawMessage, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := APIClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		switch res.StatusCode {
		case http.StatusOK:
		case http.StatusUnauthorized:
			return nil, ErrAccountSessionExpired
		case http.StatusForbidden:
			return nil, ErrAccountAccessDenied
		case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusConflict, http.StatusUpgradeRequired:
			return nil, errors.New("update the server and host, then approve remote control on the host")
		case http.StatusServiceUnavailable:
			return nil, ErrAccountHostOffline
		default:
			return nil, fmt.Errorf("device verification failed (HTTP %d)", res.StatusCode)
		}
		packet, err := io.ReadAll(io.LimitReader(res.Body, 1025))
		if err != nil || len(packet) > 1024 {
			return nil, endpointkey.ErrPairing
		}
		return packet, nil
	})
}
