package hostagent

import (
	"context"

	"xdesk/server/internal/hostagent/filetransfer"
)

func (a *Agent) fileSession(ps *peerSession) *filetransfer.Session {
	return filetransfer.New(ps.rootCtx, windowsServiceWorker(), filetransfer.Channel{
		Reply: func(raw []byte) { a.sendCtrlJSON(ps, raw) },
		Send:  func(ctx context.Context, raw []byte, binary bool) bool { return ps.sendControl(ctx, raw, binary, true) },
		Ready: func() bool {
			ps.ctrlLock.Lock()
			ch := ps.ctrlCh
			ps.ctrlLock.Unlock()
			return len(ps.relayCtrlCh) < 8 && (ch == nil || ch.BufferedAmount() < 128*1024)
		},
		Audit: func(event string) { a.auditTool(ps, event) },
	})
}
