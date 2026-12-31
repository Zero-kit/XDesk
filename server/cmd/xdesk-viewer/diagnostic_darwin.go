//go:build darwin && xdesk_quic_diagnostic

package main

import (
	"os"

	"xdesk/server/internal/viewer"
)

func init() {
	if os.Getenv("XDESK_QUIC_DIAGNOSTIC") == "1" {
		startRecoveryDiagnostic = (*viewer.Session).RunQUICRecoveryDiagnostic
	}
}
