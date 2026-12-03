package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rouxlabs/headcoach/internal/config"
)

// peer is what the daemon learned about the client at the other end of one connection.
type peer struct {
	once  sync.Once
	yours bool
}

type peerKey struct{}

// fallbackEvery is how often the daemon looks at its token file, and says it let in a client without it.
const fallbackEvery = time.Minute

// fallback keeps the daemon from repeating itself about the clients that come without the token.
type fallback struct {
	mu       sync.Mutex
	checked  time.Time
	reported time.Time
}

// forwarded tells whether a proxy passed the request on, as tailscale serve does: it then comes from
// another device, whoever runs the proxy.
func forwarded(r *http.Request) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip", "Via",
		"Tailscale-User-Login"} {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}

// withoutToken lets in a client of yours that sent no token, or an old one: an hc or a hook from before
// the token, or one that cannot read its file. The daemon writes its token file again when it is gone or
// holds another token, and says so, at most once a minute.
func (s *Server) withoutToken(r *http.Request, letIn bool) {
	s.fallback.mu.Lock()
	check := s.TokenFile != "" && s.Token != "" && time.Since(s.fallback.checked) >= fallbackEvery
	if check {
		s.fallback.checked = time.Now()
	}
	report := letIn && !strings.HasPrefix(r.UserAgent(), "Mozilla/") && time.Since(s.fallback.reported) >= fallbackEvery
	if report {
		s.fallback.reported = time.Now()
	}
	s.fallback.mu.Unlock()
	if report {
		log.Printf("let in a client of yours that sent no token: %s %s (%s)", r.Method, r.URL.Path, r.UserAgent())
	}
	if check && config.ReadTokenFile(s.TokenFile) != s.Token {
		if err := config.WriteTokenFile(s.TokenFile, s.Token); err != nil {
			log.Printf("cannot write the token file %s again: %v", s.TokenFile, err)
		} else {
			log.Printf("wrote the token file %s again: it was gone or held another token", s.TokenFile)
		}
	}
}

// ConnContext gives each connection a place to remember who is at its other end: the daemon looks once
// per connection, not once per request. Set it as the http.Server's ConnContext.
func ConnContext(ctx context.Context, _ net.Conn) context.Context {
	return context.WithValue(ctx, peerKey{}, &peer{})
}

// yours tells whether a request comes from a program on this computer that runs as the user the daemon
// runs as: your browser, or an hc from before the token. Another account, or a proxy that runs as
// root or as another user, is not you.
func (s *Server) yours(r *http.Request) bool {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if local == nil {
		return false
	}
	check := func() bool { return s.PeerIsYou(r.RemoteAddr, local.String()) }
	if p, ok := r.Context().Value(peerKey{}).(*peer); ok {
		p.once.Do(func() { p.yours = check() })
		return p.yours
	}
	return check()
}

// peerIsYou tells whether the socket of the client at address client, connected to server, belongs to
// the user the daemon runs as. It reads /proc/net/tcp on Linux and asks lsof on macOS; elsewhere, or
// when it cannot tell, the answer is no.
func peerIsYou(client, server string) bool {
	c, err := netip.ParseAddrPort(client)
	if err != nil {
		return false
	}
	srv, err := netip.ParseAddrPort(server)
	if err != nil || c.Addr().Unmap() != srv.Addr().Unmap() && !c.Addr().IsLoopback() {
		return false // another machine: no socket of its own here to look at
	}
	uid := -1
	switch runtime.GOOS {
	case "linux":
		for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
			if raw, err := os.ReadFile(table); err == nil {
				if found, ok := procNetUID(raw, c, srv); ok {
					uid = found
					break
				}
			}
		}
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		lsof := "/usr/sbin/lsof"
		if _, err := os.Stat(lsof); err != nil {
			lsof = "lsof"
		}
		// lsof shows the sockets of your own programs only: another account's stays hidden.
		out, _ := exec.CommandContext(ctx, lsof, "-nP", "-w", "-a", "-iTCP@"+client, "-sTCP:ESTABLISHED", "-F", "un").Output()
		if found, ok := lsofUID(out, c, srv); ok {
			uid = found
		}
	}
	return uid >= 0 && uid == os.Getuid()
}

// procNetUID finds, in a /proc/net/tcp table, the socket from client to server, and returns its owner.
func procNetUID(table []byte, client, server netip.AddrPort) (int, bool) {
	sc := bufio.NewScanner(bytes.NewReader(table))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 8 || fields[0] == "sl" {
			continue
		}
		local, ok1 := procAddr(fields[1])
		remote, ok2 := procAddr(fields[2])
		if !ok1 || !ok2 || !sameAddrPort(local, client) || !sameAddrPort(remote, server) {
			continue
		}
		if uid, err := strconv.Atoi(fields[7]); err == nil {
			return uid, true
		}
	}
	return 0, false
}

// procAddr reads an address of /proc/net/tcp: the IP as 32-bit words in the host's byte order, in hex,
// then the port in hex.
func procAddr(field string) (netip.AddrPort, bool) {
	ipHex, portHex, found := strings.Cut(field, ":")
	raw, err := hex.DecodeString(ipHex)
	port, perr := strconv.ParseUint(portHex, 16, 16)
	if !found || err != nil || perr != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.AddrPort{}, false
	}
	ip := make([]byte, len(raw))
	for i := 0; i < len(raw); i += 4 {
		binary.BigEndian.PutUint32(ip[i:], binary.NativeEndian.Uint32(raw[i:]))
	}
	addr, ok := netip.AddrFromSlice(ip)
	return netip.AddrPortFrom(addr, uint16(port)), ok
}

func sameAddrPort(a, b netip.AddrPort) bool {
	return a.Port() == b.Port() && a.Addr().Unmap() == b.Addr().Unmap()
}

// lsofUID finds, in the output of lsof -F un, the socket from client to server, and returns its owner.
// The daemon's end of the same connection goes the other way, and is skipped.
func lsofUID(out []byte, client, server netip.AddrPort) (int, bool) {
	uid := -1
	want := lsofAddr(client) + "->" + lsofAddr(server)
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "u"):
			uid, _ = strconv.Atoi(line[1:])
		case line == "n"+want && uid >= 0:
			return uid, true
		}
	}
	return 0, false
}

func lsofAddr(a netip.AddrPort) string {
	return net.JoinHostPort(a.Addr().Unmap().String(), strconv.Itoa(int(a.Port())))
}
