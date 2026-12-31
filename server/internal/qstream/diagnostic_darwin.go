//go:build darwin && xdesk_quic_diagnostic

package qstream

// DropForDiagnostic closes the wire connection while leaving the regular
// reader and its disconnect callback responsible for recovery.
func (cc *ClientConn) DropForDiagnostic() error {
	return cc.conn.CloseWithError(0, "QUIC recovery diagnostic")
}
