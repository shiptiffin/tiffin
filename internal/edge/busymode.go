package edge

import "sync/atomic"

var busyModeSource atomic.Pointer[func() string]

// SetBusyModeSource registers where the box-wide mode of the limit on
// requests at once comes from (the protect module; switchboard.Mode*). Every
// switchboard table sent to the edge carries it.
func SetBusyModeSource(fn func() string) { busyModeSource.Store(&fn) }

func busyMode() string {
	if fn := busyModeSource.Load(); fn != nil {
		return (*fn)()
	}
	return ""
}
