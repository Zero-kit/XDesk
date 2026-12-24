package portforward

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
)

const Purpose = "port_forward"
const ProtocolVersion = 1

type openRequest struct {
	Rule string `json:"rule_id"`
	Host string `json:"target_host"`
	Port uint16 `json:"target_port"`
}

func (r openRequest) valid() bool {
	return len(r.Rule) > 0 && len(r.Rule) <= 128 && strings.TrimSpace(r.Rule) == r.Rule &&
		len(r.Host) > 0 && len(r.Host) <= 254 && r.Port != 0
}

type result struct {
	Version int        `json:"protocol_version,omitempty"`
	Error   string     `json:"error,omitempty"`
	IP      netip.Addr `json:"resolved_ip,omitempty"`
}

func encodeResult(version int, err error) []byte {
	out := result{Version: version}
	if err != nil {
		out.Error = errorCode(err)
		var target *TargetError
		if errors.As(err, &target) {
			out.IP = target.IP
		}
	}
	data, _ := json.Marshal(out)
	return data
}

var operationErrors = []error{ErrDisabled, ErrDenied, ErrResolve, ErrConnect, ErrRefused, ErrTimeout, ErrLimit, ErrRevoked, ErrSessionExpired}

func errorCode(err error) string {
	for _, known := range operationErrors {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return ErrConnect.Error()
}

func decodeResult(data []byte, version int) error {
	var out result
	if json.Unmarshal(data, &out) != nil || out.Version != version {
		return ErrProtocol
	}
	if out.Error == "" {
		return nil
	}
	for _, known := range operationErrors {
		if known.Error() == out.Error {
			return &TargetError{Kind: known, IP: out.IP}
		}
	}
	return ErrProtocol
}

var ErrProtocol = errors.New("port_forward_protocol_error")
