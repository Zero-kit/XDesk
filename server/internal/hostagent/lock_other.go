//go:build !windows && !linux && !(darwin && cgo)

package hostagent

import (
	"fmt"
	"runtime"
)

func LockWorkstation() error {
	return fmt.Errorf("desktop lock unavailable on %s", runtime.GOOS)
}
