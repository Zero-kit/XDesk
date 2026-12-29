//go:build !windows && !(darwin && cgo) && !(linux && !android && cgo)

package fileclipboard

func Available() bool                                       { return false }
func Sequence() uint64                                      { return 0 }
func ReadFiles() ([]string, bool)                           { return nil, false }
func Offer([]string, func() bool, func() ([]string, error)) {}

func invalidateInactiveOffer() {}
