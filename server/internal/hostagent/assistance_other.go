//go:build !windows

package hostagent

import (
	"context"
	"os"

	"xdesk/server/internal/hostagent/consent"
)

func supportsAssistance() bool { return os.Geteuid() != 0 }

func confirmAssistance(ctx context.Context) bool {
	return supportsAssistance() && consent.PromptAssistance(ctx)
}
