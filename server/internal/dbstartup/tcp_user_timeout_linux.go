// Added by the mouse9527/multica fork (M-879): TCP_USER_TIMEOUT on database sockets.

package dbstartup

import (
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// controlTCPUserTimeout sets TCP_USER_TIMEOUT on TCP sockets before connect.
// Unix-domain sockets are left untouched.
func controlTCPUserTimeout(network, _ string, c syscall.RawConn) error {
	if !strings.HasPrefix(network, "tcp") {
		return nil
	}
	var sockErr error
	if err := c.Control(func(fd uintptr) {
		sockErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, int(tcpUserTimeout.Milliseconds()))
	}); err != nil {
		return err
	}
	return sockErr
}
