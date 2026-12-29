// Package hostlang selects messages for the local host and its service helpers.
package hostlang

import "os"

// Text uses the launcher's language for local messages. Remote control
// replies use codes so each connected client chooses its own language.
func Text(zh, en string) string {
	if os.Getenv("XDESK_LANGUAGE") == "en-US" {
		return en
	}
	return zh
}
