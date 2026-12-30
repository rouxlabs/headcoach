package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/rouxlabs/headcoach/internal/config"
	"github.com/rouxlabs/headcoach/internal/install"
	"github.com/rouxlabs/headcoach/internal/server"
	"github.com/rouxlabs/headcoach/internal/store"
	"github.com/rouxlabs/headcoach/internal/theme"
	"github.com/rouxlabs/headcoach/internal/tmux"
	"github.com/rouxlabs/headcoach/internal/version"
)

// cmdServe runs the daemon until it is told to stop.
func cmdServe(e *env, p parsed) error {
	cfg, err := config.Load("")
	if err != nil {
		return err
	}
	// hc and the hooks send the token the file holds; the daemon lets in what runs as you without it.
	// A new one at each start: an old one may have reached a program that held the port meanwhile.
	token, err := config.NewToken()
	if err != nil {
		log.Printf("hc and the hooks cannot read the token, the daemon lets them in as they run as you: %v", err)
	}
	_, _ = install.HookScript() // an upgrade may ship a newer hook; a failure here must not stop the daemon
	st, err := store.Open(cfg.DB)
	if err != nil {
		return err
	}
	defer st.Close()
	closeState(cfg)

	tm := &tmux.Client{Keys: cfg.Keys}
	if cfg.PrivateTmux {
		// Sessions already open get the keys of this version, such as the switcher of recent tasks.
		exe, _ := os.Executable()
		if err := tm.Configure(cfg.TmuxSocket(), cfg.TmuxConf(), exe); err != nil {
			log.Printf("the board's tmux keeps its config: %v", err)
		}
	}
	// A color is no reason to stop the daemon: the web board does without a bad theme.
	_, bad := theme.List(config.ThemesDir())
	for _, err := range bad {
		log.Printf("the web board leaves a theme out: %v", err)
	}
	daemon := server.New(cfg, st, tm)
	daemon.Token, daemon.TokenFile = token, config.TokenPath()
	handler := daemon.Handler()
	loopsDone := make(chan struct{})
	defer close(loopsDone)
	go daemon.RunSchedules(loopsDone)
	go daemon.RunInbox(loopsDone)
	go daemon.RunTalk(loopsDone)
	go daemon.RunSweep(loopsDone)
	if p.has("verbose") {
		handler = logged(handler)
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("Cannot listen on %s: %v", addr, err)
	}
	// No write timeout: asking about a session takes as long as Claude Code takes to answer.
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, ConnContext: server.ConnContext}
	srv.RegisterOnShutdown(daemon.Shutdown) // the streams of what the master says end, so the daemon stops at once
	log.Printf("hc %s serves %s, database %s", version.Version, cfg.URL(), cfg.DB)
	if openNetwork(cfg.Host) {
		log.Printf("host %s serves plain HTTP: what a phone sends, its cookie too, crosses that network as it is. "+
			"Reach the board from another device through tailscale serve instead", cfg.Host)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-stop:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

// closeState makes what the board keeps readable by you only: the state directory, the daemon's log and
// the handoffs, which an older hc left open to the other accounts of the computer.
func closeState(cfg *config.Config) {
	for path, mode := range map[string]os.FileMode{
		config.StateDir():                  0o700,
		filepath.Dir(cfg.HandoffPath("x")): 0o700,
		install.LogPath():                  0o600,
	} {
		if err := os.Chmod(path, mode); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("cannot close %s to the other accounts: %v", path, err)
		}
	}
}

// logged prints one line per request.
func logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		seen := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(seen, r)
		log.Printf("%s %s %d %s", r.Method, r.URL.Path, seen.status, time.Since(start).Round(time.Millisecond))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap lets an attach take the connection over: a WebSocket hijacks it from the writer underneath.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// tailnet holds the addresses of a Tailscale network, whose traffic WireGuard encrypts.
var tailnet = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48")}

// openNetwork says whether the daemon listens where plain HTTP crosses a network: not loopback, not a tailnet.
func openNetwork(host string) bool {
	if host == "localhost" {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return true // a name, or every address
	}
	if ip.IsLoopback() {
		return false
	}
	for _, p := range tailnet {
		if p.Contains(ip.Unmap()) {
			return false
		}
	}
	return true
}
