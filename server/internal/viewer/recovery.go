package viewer

import (
	"os"
	"time"
)

var (
	baselineRecovery = os.Getenv("XDESK_RECOVERY_BASELINE") == "1"
	traceRecovery    = os.Getenv("XDESK_RECOVERY_STATS") == "1"
)

func (a *attempt) logRecovery(now time.Time) {
	count, total, dec := a.watch.stats(now)
	a.recovery.Log(a.id, count, total, dec)
}
