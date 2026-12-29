package hostagent

import (
	"encoding/json"
	"strings"
)

func assistanceID(id string) bool {
	return strings.HasPrefix(id, "assist_")
}

func (ps *peerSession) assistance() bool {
	return assistanceID(ps.recoveryID)
}

// Reserve the namespace before any signaling dispatch (including forwarding,
// previews, wake and device power). No transport handover or tool parameters
// may be attached to a one-time assistance request.
func validAssistanceRequest(env signalingEnvelope) bool {
	if !assistanceID(env.SessionID) || env.SessionID == "assist_" || env.From == "" ||
		env.Type != "relay.request" || env.Purpose != "" || env.Candidate ||
		env.CandidateFor != "" || env.CandidatePeer != "" {
		return false
	}
	if len(env.Payload) == 0 {
		return true
	}
	var fields map[string]string
	return json.Unmarshal(env.Payload, &fields) == nil && len(fields) == 1 && fields["mode"] == "desktop"
}

// Allow basic desktop input and transport maintenance only. In particular,
// new control verbs, stream preferences, shortcuts and tools default to off.
func assistanceControl(kind string) bool {
	switch kind {
	case "key", "mb", "input.reset", "relay.ping", "keyframe.req":
		return true
	}
	return false
}

// A background publisher can bypass request dispatch. Enforce the same
// boundary again where all outbound control messages enter the transport.
func assistanceReply(payload []byte, binary bool) bool {
	var msg struct{ Type string }
	if binary || json.Unmarshal(payload, &msg) != nil {
		return false
	}
	switch msg.Type {
	case "stream.state", "video.rotation", "host.status", "relay.pong":
		return true
	}
	return false
}
