package stream

import (
	"net/url"
	"strings"
)

func websocketBase(server string) string {
	base := strings.TrimRight(server, "/")
	if rest, ok := strings.CutPrefix(base, "https://"); ok {
		return "wss://" + rest
	}
	if rest, ok := strings.CutPrefix(base, "http://"); ok {
		return "ws://" + rest
	}
	return base
}

func HostSignalURL(server, deviceID string) string {
	return websocketBase(server) + "/ws?role=host&account_access=1&device_id=" + url.QueryEscape(deviceID)
}

func ControllerSignalURL(server string) string {
	return websocketBase(server) + "/ws?role=controller"
}

func RelayURL(server, sessionID, role string) string {
	return websocketBase(server) + "/ws/relay?session_id=" + url.QueryEscape(sessionID) + "&role=" + url.QueryEscape(role)
}
