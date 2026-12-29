// Package privacy owns local display and audio blackout, including recovery
// after process exit. Peer permissions and signaling stay in hostagent.
package privacy

import "sync/atomic"

type callbacks struct{ changed, emergency func() }

var events atomic.Pointer[callbacks]

// Bind connects the platform workers to the host's current output owner.
func Bind(changed, emergency func()) { events.Store(&callbacks{changed, emergency}) }
func reportPrivacyChange() {
	if h := events.Load(); h != nil {
		h.changed()
	}
}
func emergencyPrivacyOff() {
	if h := events.Load(); h != nil {
		h.emergency()
	} else {
		Blackout(false)
	}
}
