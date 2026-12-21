package hostagent

import "os"

// Only local service commands use the launcher's language. Remote control
// replies use codes so each connected client chooses its own language.
func hostText(zh, en string) string {
	if os.Getenv("XDESK_LANGUAGE") == "en-US" {
		return en
	}
	return zh
}
