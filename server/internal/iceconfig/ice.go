// Package iceconfig loads WebRTC server settings for hosts and viewers.
// Each caller owns its cache and decides when to use the fallback.
package iceconfig

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"xdesk/server/internal/product"
	"xdesk/server/internal/stream"

	"github.com/pion/webrtc/v4"
)

var ErrTransport = errors.New("ICE server request failed")

func Fallback() []webrtc.ICEServer {
	return []webrtc.ICEServer{{URLs: []string{product.FallbackSTUNURL}}}
}

// STUNAddresses returns UDP probe targets in server order, without URI parameters.
func STUNAddresses(servers []webrtc.ICEServer) []string {
	var targets []string
	for _, server := range servers {
		for _, raw := range server.URLs {
			scheme, rest, ok := strings.Cut(strings.TrimSpace(raw), ":")
			if !ok || !strings.EqualFold(scheme, "stun") {
				continue
			}
			address, _, _ := strings.Cut(rest, "?")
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
		return nil, errors.Join(ErrTransport, err)
	}
	defer resp.Body.Close()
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
	if err := json.NewDecoder(body).Decode(&out); err != nil {
		return nil, err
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
