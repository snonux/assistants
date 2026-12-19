package daemon

import (
	"net"
	"os"
	"runtime"
	"testing"
)

// The kernel's table names the user at the other end of a loopback
// connection: here both ends are this test.
func TestCallerUID(t *testing.T) {
	if got, err := procAddr("127.0.0.1:8081"); err != nil || got != "0100007F:1F91" {
		t.Fatalf("procAddr: %q %v", got, err)
	}
	if _, err := procAddr("[::1]:8081"); err == nil {
		t.Error("an IPv6 address was written as IPv4")
	}
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc/net/tcp")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if uid, err := callerUID(conn.LocalAddr().String(), ln.Addr().String()); err != nil || uid != os.Getuid() {
		t.Errorf("caller: uid %d, %v; want %d", uid, err, os.Getuid())
	}
	// Another listener's port: this socket is not a call to it.
	if _, err := callerUID(conn.LocalAddr().String(), "127.0.0.1:1"); err == nil {
		t.Error("a socket to another port was taken for a caller")
	}
}
