// Added by the mouse9527/multica fork (M-879).

package dbstartup

import (
	"context"
	"net"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestNewDialerSetsTCPDeadPeerOptions(t *testing.T) {
	assertDeadPeerOptions(t, newDialer(time.Second).DialContext)
}

// Both the Multica fallback and a native connect_timeout must keep the options.
func TestParsePoolConfigDialerSetsTCPDeadPeerOptions(t *testing.T) {
	t.Setenv("PGCONNECT_TIMEOUT", "")
	t.Setenv("PGSERVICE", "")
	for _, databaseURL := range []string{
		"postgres://user:pass@localhost:5432/db?sslmode=disable",
		"postgres://user:pass@localhost:5432/db?sslmode=disable&connect_timeout=3",
	} {
		t.Run(databaseURL, func(t *testing.T) {
			cfg, err := ParsePoolConfig(databaseURL, 5*time.Second)
			if err != nil {
				t.Fatalf("ParsePoolConfig: %v", err)
			}
			assertDeadPeerOptions(t, cfg.ConnConfig.DialFunc)
		})
	}
}

func assertDeadPeerOptions(t *testing.T, dial func(context.Context, string, string) (net.Conn, error)) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			defer c.Close()
			time.Sleep(time.Second)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dial(ctx, "tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	raw, err := conn.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatalf("syscall conn: %v", err)
	}
	want := map[string]struct {
		level, opt, value int
	}{
		"SO_KEEPALIVE":     {syscall.SOL_SOCKET, syscall.SO_KEEPALIVE, 1},
		"TCP_KEEPIDLE":     {unix.IPPROTO_TCP, unix.TCP_KEEPIDLE, int(tcpKeepAliveIdle / time.Second)},
		"TCP_KEEPINTVL":    {unix.IPPROTO_TCP, unix.TCP_KEEPINTVL, int(tcpKeepAliveInterval / time.Second)},
		"TCP_KEEPCNT":      {unix.IPPROTO_TCP, unix.TCP_KEEPCNT, tcpKeepAliveCount},
		"TCP_USER_TIMEOUT": {unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, int(tcpUserTimeout.Milliseconds())},
	}
	for name, w := range want {
		var got int
		var getErr error
		if err := raw.Control(func(fd uintptr) {
			got, getErr = unix.GetsockoptInt(int(fd), w.level, w.opt)
		}); err != nil {
			t.Fatalf("%s: control: %v", name, err)
		}
		if getErr != nil {
			t.Fatalf("%s: getsockopt: %v", name, getErr)
		}
		if name == "SO_KEEPALIVE" {
			got = min(got, 1)
		}
		if got != w.value {
			t.Errorf("%s = %d, want %d", name, got, w.value)
		}
	}
}

func TestControlTCPUserTimeoutIgnoresUnixSockets(t *testing.T) {
	if err := controlTCPUserTimeout("unix", "/tmp/.s.PGSQL.5432", nil); err != nil {
		t.Fatalf("unix socket: %v", err)
	}
}
