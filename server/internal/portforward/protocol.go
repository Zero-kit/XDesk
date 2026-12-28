package portforward

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
)

const Purpose = "port_forward"

const (
	ProtocolTCP = "tcp"
	ProtocolUDP = "udp"
)

func ValidProtocol(protocol string) bool {
	return protocol == ProtocolTCP || protocol == ProtocolUDP
}

const forwardVersion = 2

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
	Version int        `json:"version,omitempty"`
	OK      bool       `json:"ok"`
	Error   string     `json:"error,omitempty"`
	IP      netip.Addr `json:"resolved_ip,omitempty"`
}

func encodeResult(err error) []byte {
	return encodeReply(err, 0)
}

func encodeReply(err error, version int) []byte {
	out := result{OK: err == nil, Version: version}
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

var operationErrors = []error{ErrDisabled, ErrDenied, ErrResolve, ErrConnect, ErrRefused, ErrTimeout, ErrLimit, ErrRevoked, ErrSessionExpired, ErrProtocol}

func errorCode(err error) string {
	for _, known := range operationErrors {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return ErrConnect.Error()
}

func decodeResult(data []byte) error {
	var out result
	if json.Unmarshal(data, &out) != nil {
		return ErrProtocol
	}
	return out.operationError()
}

func (out result) operationError() error {
	if out.OK != (out.Error == "") {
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

func decodeReady(data []byte) error {
	var reply result
	if json.Unmarshal(data, &reply) != nil || reply.Version != forwardVersion {
		return ErrProtocol
	}
	return reply.operationError()
}
