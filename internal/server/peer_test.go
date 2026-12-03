package server

import (
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/rouxlabs/headcoach/internal/config"
)

func TestYourOwnProgramsNeedNoToken(t *testing.T) {
	f := newFixture(t)
	yours, asked := true, []string{}
	f.srv.PeerIsYou = func(client, server string) bool {
		asked = append(asked, client+" "+server)
		return yours
	}

	// An hc, a hook or a browser from before the token, that runs as you: all of the board, hooks included.
	if res := f.do("GET", "/api/tasks", nil, "Authorization", ""); res.status != 200 {
		t.Errorf("tasks: %d %s", res.status, res.raw)
	}
	if res := f.do("GET", "/api/devices", nil, "Authorization", "Bearer old"); res.status != 200 {
		t.Errorf("devices with an old token: %d %s", res.status, res.raw)
	}
	if len(asked) == 0 || asked[0] != "127.0.0.1:50000 127.0.0.1:7337" {
		t.Errorf("asked %q", asked)
	}
	// The page needs no one: nobody is asked.
	asked = nil
	if res := f.do("GET", "/", nil, "Authorization", ""); res.status != 200 || len(asked) != 0 {
		t.Errorf("page: %d, asked %q", res.status, asked)
	}
	// A proxy that runs as you passes on the requests of other devices: they still need a pairing.
	for _, h := range []string{"X-Forwarded-For", "Forwarded", "X-Forwarded-Proto", "Tailscale-User-Login", "Via"} {
		if res := f.do("GET", "/api/tasks", nil, "Authorization", "", h, "x"); res.status != http.StatusUnauthorized {
			t.Errorf("through a proxy, %s: %d", h, res.status)
		}
	}
	// Another user of this computer gets nothing.
	yours = false
	if res := f.do("GET", "/api/tasks", nil, "Authorization", ""); res.status != http.StatusUnauthorized {
		t.Errorf("another user: %d", res.status)
	}
	if res := f.do("POST", "/api/hook", obj{}, "Authorization", ""); res.status != http.StatusForbidden {
		t.Errorf("another user's hook: %d", res.status)
	}
}

func TestTheDaemonWritesItsTokenFileAgain(t *testing.T) {
	f := newFixture(t)
	f.srv.TokenFile = filepath.Join(f.tmp, "state", "token")
	again := func() {
		f.srv.fallback.checked = time.Time{} // a minute later
		f.do("GET", "/api/tasks", nil, "Authorization", "")
	}

	// Gone: written again.
	again()
	if got := config.ReadTokenFile(f.srv.TokenFile); got != testToken {
		t.Errorf("token file holds %q", got)
	}
	if info, err := os.Stat(f.srv.TokenFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("token file %v, %v", info, err)
	}
	// Another token: the one the daemon asks for.
	if err := config.WriteTokenFile(f.srv.TokenFile, "another"); err != nil {
		t.Fatal(err)
	}
	again()
	if got := config.ReadTokenFile(f.srv.TokenFile); got != testToken {
		t.Errorf("token file holds %q", got)
	}
	// At most once a minute.
	if err := config.WriteTokenFile(f.srv.TokenFile, "another"); err != nil {
		t.Fatal(err)
	}
	f.do("GET", "/api/tasks", nil, "Authorization", "")
	if got := config.ReadTokenFile(f.srv.TokenFile); got != "another" {
		t.Errorf("token file holds %q", got)
	}
}

func TestTheDaemonLooksOncePerConnection(t *testing.T) {
	f := newFixture(t)
	calls := 0
	f.srv.PeerIsYou = func(client, server string) bool {
		calls++
		return true
	}
	daemon := httptest.NewUnstartedServer(f.h)
	daemon.Config.ConnContext = ConnContext
	daemon.Start()
	defer daemon.Close()
	client := daemon.Client()
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest("GET", daemon.URL+"/api/tasks", nil)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body) // read to the end, so the connection serves the next request
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Errorf("request %d: %d", i, res.StatusCode)
		}
	}
	if calls != 1 {
		t.Errorf("looked %d times", calls)
	}
}

func TestPeerIsYouOnThisComputer(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("hc tells who a client is on Linux and macOS only")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server := <-accepted
	defer server.Close()

	// This test is the client, and runs as you.
	if !peerIsYou(server.RemoteAddr().String(), server.LocalAddr().String()) {
		t.Errorf("the test itself is not you")
	}
	// No socket from that port: not you.
	gone := netip.MustParseAddrPort(server.RemoteAddr().String())
	if peerIsYou(netip.AddrPortFrom(gone.Addr(), gone.Port()+1).String(), server.LocalAddr().String()) {
		t.Errorf("a client that does not exist is you")
	}
	// Another machine: not you, without looking.
	if peerIsYou("100.64.0.9:50000", server.LocalAddr().String()) || peerIsYou("garbage", "127.0.0.1:7337") {
		t.Errorf("another machine is you")
	}
}

func TestProcNetUID(t *testing.T) {
	client, server := netip.MustParseAddrPort("127.0.0.1:50000"), netip.MustParseAddrPort("127.0.0.1:7337")
	// /proc/net/tcp writes the IP in the host's byte order: these lines are those of a little-endian machine.
	if binary.NativeEndian.Uint16([]byte{1, 0}) != 1 {
		t.Skip("the sample lines are those of a little-endian machine")
	}
	tcp := []byte(`  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1CA9 00000000:0000 0A 00000000:00000000 00:00000000 00000000   501        0 1 1 0000000000000000 100 0 0 10 0
   1: 0100007F:1CA9 0100007F:C350 01 00000000:00000000 00:00000000 00000000   501        0 2 1 0000000000000000 20 4 30 10 -1
   2: 0100007F:C350 0100007F:1CA9 01 00000000:00000000 00:00000000 00000000  1001        0 3 1 0000000000000000 20 4 30 10 -1
`)
	if uid, ok := procNetUID(tcp, client, server); !ok || uid != 1001 {
		t.Errorf("uid %d, %v", uid, ok)
	}
	if _, ok := procNetUID(tcp, netip.MustParseAddrPort("127.0.0.1:50001"), server); ok {
		t.Errorf("found a client that is not there")
	}
	// An IPv4 client of a daemon on an IPv6 socket.
	tcp6 := []byte(`  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0000000000000000FFFF00000100007F:C350 0000000000000000FFFF00000100007F:1CA9 01 00000000:00000000 00:00000000 00000000  1002        0 4 1 0000000000000000 20 4 30 10 -1
`)
	if uid, ok := procNetUID(tcp6, client, server); !ok || uid != 1002 {
		t.Errorf("tcp6 uid %d, %v", uid, ok)
	}
}

func TestLsofUID(t *testing.T) {
	client, server := netip.MustParseAddrPort("127.0.0.1:50000"), netip.MustParseAddrPort("127.0.0.1:7337")
	out := []byte("p100\nu501\nf9\nn127.0.0.1:7337->127.0.0.1:50000\np200\nu" + strconv.Itoa(1001) + "\nf7\nn127.0.0.1:50000->127.0.0.1:7337\n")
	if uid, ok := lsofUID(out, client, server); !ok || uid != 1001 {
		t.Errorf("uid %d, %v", uid, ok)
	}
	// Only the daemon's own end: the client's process is hidden, as another user's is.
	if _, ok := lsofUID([]byte("p100\nu501\nf9\nn127.0.0.1:7337->127.0.0.1:50000\n"), client, server); ok {
		t.Errorf("found a hidden client")
	}
	// A socket of yours from the same port, to somewhere else, is not the client.
	if _, ok := lsofUID([]byte("p100\nu501\nf9\nn127.0.0.1:50000->127.0.0.1:443\n"), client, server); ok {
		t.Errorf("found a client on another connection")
	}
	v6 := netip.MustParseAddrPort("[::1]:7337")
	if uid, ok := lsofUID([]byte("p1\nu501\nf3\nn[::1]:50000->[::1]:7337\n"), netip.MustParseAddrPort("[::1]:50000"), v6); !ok || uid != 501 {
		t.Errorf("IPv6: %d, %v", uid, ok)
	}
}
