// Package iceconfig loads WebRTC server settings for hosts and viewers.
// Only use endpoints authorized by this deployment. Failed lookups never add public probes.
package iceconfig

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"xdesk/server/internal/stream"

	"github.com/pion/webrtc/v4"
)

// STUNAddresses returns UDP probe targets in server order, without URI parameters.
func STUNAddresses(servers []webrtc.ICEServer) []string {
	var targets []string
	for _, server := range servers {
		for _, raw := range server.URLs {
			scheme, rest, ok := strings.Cut(strings.TrimSpace(raw), ":")
			if !ok || !strings.EqualFold(scheme, "stun") {
				continue
			}
			address, _, _ := strings.Cut(strings.TrimPrefix(rest, "//"), "?")
			if address != "" {
				targets = append(targets, address)
			}
		}
	}
	return targets
}

func Fetch(ctx context.Context, serverURL, token string) ([]webrtc.ICEServer, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serverURL+"/api/ice", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := stream.APIClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil, errors.New("ICE server request failed: " + resp.Status)
	}
	return decode(resp.Body)
}

func decode(body io.Reader) ([]webrtc.ICEServer, error) {
	var out struct {
		ICEServers []struct {
			URLs       any    `json:"urls"`
			Username   string `json:"username"`
			Credential string `json:"credential"`
		} `json:"ice_servers"`
	}
	const maxResponse = 256 << 10
	payload, err := io.ReadAll(io.LimitReader(body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(payload) > maxResponse {
		return nil, errors.New("ICE server response exceeds 256 KiB")
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return nil, err
	}
	if out.ICEServers == nil {
		return nil, errors.New("missing ICE server list")
	}
	fresh := make([]webrtc.ICEServer, 0, len(out.ICEServers))
	for _, s := range out.ICEServers {
		var urls []string
		switch v := s.URLs.(type) {
		case string:
			urls = []string{v}
		case []any:
			for _, item := range v {
				if str, ok := item.(string); ok {
					urls = append(urls, str)
				}
			}
		}
		if len(urls) > 0 {
			fresh = append(fresh, webrtc.ICEServer{
				URLs:       urls,
				Username:   s.Username,
				Credential: s.Credential,
			})
		}
	}
	return fresh, nil
}
