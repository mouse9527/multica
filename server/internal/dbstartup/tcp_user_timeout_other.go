// Added by the mouse9527/multica fork (M-879): TCP_USER_TIMEOUT is Linux-only.

//go:build !linux

package dbstartup

import "syscall"

// controlTCPUserTimeout is a no-op where TCP_USER_TIMEOUT is unavailable;
// keepalive settings on the dialer still apply.
func controlTCPUserTimeout(string, string, syscall.RawConn) error {
	return nil
}
