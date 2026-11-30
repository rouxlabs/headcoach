package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rouxlabs/headcoach/internal/config"
)

const (
	deviceCookie  = "hc_device"
	codeAlphabet  = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O or 1/I to misread
	codeLength    = 8
	codeTTL       = 10 * time.Minute
	loginTTL      = time.Minute // hc open's code: the browser it opens uses it at once
	maxWrongCodes = 5
	cookieAge     = 400 * 24 * time.Hour // the longest a browser keeps a cookie
	seenEvery     = time.Minute
)

// pending is a code hc pair or hc open handed out, waiting for its device.
type pending struct {
	name    string
	expires time.Time
	login   bool // from hc open: the browser of this computer, under a name no other device holds
}

// pairing holds the codes handed out, and what the paired devices last did.
type pairing struct {
	mu    sync.Mutex
	codes map[string]pending // by code
	wrong int
	seen  map[string]time.Time
}

// access is what a request may reach.
type access int

const (
	anyone access = iota // the page, its icons and the pairing
	device               // a paired browser or phone: the board, without hooks nor pairing
	owner                // a client that sends the token: hc, the hooks and the status line
)

// deviceToken is the context key of the token a paired device sent.
type deviceToken struct{}

// openToAll is what anyone may load: the page, and the pairing itself.
func openToAll(r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "GET /", "GET /manifest.webmanifest", "GET /icon.svg", "GET /icon-192.png", "GET /icon-512.png", "POST /api/pair":
		return true
	}
	return false
}

// ownerOnly is what only a client with the token reaches, never a paired device: hooks, and the pairing
// of other devices.
func ownerOnly(r *http.Request) bool {
	p := r.URL.Path
	return p == "/api/hook" || p == "/api/status" || p == "/api/pair/code" || strings.HasPrefix(p, "/api/devices")
}

// knownHost tells whether a Host header names the daemon: its loopback names, the configured host, or a
// tailnet name. A page on any website can rename itself to 127.0.0.1 (DNS rebinding): its own name is
// refused.
func (s *Server) knownHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	switch {
	case host == "127.0.0.1" || host == "localhost" || host == "::1":
		return true
	case s.cfg.Host != "" && host == s.cfg.Host:
		return true
	}
	return strings.HasSuffix(host, ".ts.net")
}

// refuse checks a request before its handler. Whatever its address or its headers say, it reaches the
// board only with the token, a paired device's cookie, or from a program that runs as you on this
// computer: a proxy or a tunnel makes any client look local. It returns a zero status, and the request
// to go on with, when it may go on.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request) (int, string, *http.Request) {
	if !s.knownHost(r.Host) {
		return http.StatusForbidden, "Unknown host", r
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if _, rest, found := strings.Cut(origin, "://"); !found || rest != r.Host {
			return http.StatusForbidden, "Requests from other origins are refused", r
		}
	}
	// A page on another origin cannot send JSON without asking first, and nothing here answers that question.
	if r.ContentLength != 0 && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return http.StatusUnsupportedMediaType, "Send application/json", r
	}
	// The token stays on this computer: through a proxy, a request is another device's, whatever it carries.
	level, name, token := anyone, "", ""
	if s.Token != "" && !forwarded(r) &&
		subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.Token)) == 1 {
		level = owner
	} else if c, err := r.Cookie(deviceCookie); err == nil && c.Value != "" {
		if name, err = s.st.DeviceByToken(c.Value); err != nil {
			return http.StatusInternalServerError, "Internal error: " + err.Error(), r
		}
		if name != "" {
			level, token = device, c.Value
		}
	}
	// What runs as you on this computer can read the token file anyway: a client of yours that does not
	// send it is let in, unless a proxy, which may run as you, passed the request on.
	if level == anyone && !forwarded(r) {
		mine := !openToAll(r) && s.yours(r)
		s.withoutToken(r, mine)
		if mine {
			level = owner
		}
	}
	switch {
	case ownerOnly(r) && level != owner:
		return http.StatusForbidden, "Only the computer running hc can do this", r
	case openToAll(r) || level == owner:
		return 0, "", r
	case level == anyone && strings.HasPrefix(r.UserAgent(), "Go-http-client/"):
		return http.StatusUnauthorized, "This hc sent no token: restart it if it is older than the daemon, and check it can read " +
			config.TokenPath(), r
	case level == anyone:
		return http.StatusUnauthorized, "Log in: run hc open on the computer, or hc pair <name> for another device", r
	}
	s.seen(w, r, name)
	return 0, "", r.WithContext(context.WithValue(r.Context(), deviceToken{}, token))
}

// seen records a paired device's visit, at most once a minute, and keeps its cookie from expiring.
func (s *Server) seen(w http.ResponseWriter, r *http.Request, name string) {
	s.pair.mu.Lock()
	if s.pair.seen == nil {
		s.pair.seen = map[string]time.Time{}
	}
	fresh := time.Since(s.pair.seen[name]) < seenEvery
	if !fresh {
		s.pair.seen[name] = time.Now()
	}
	s.pair.mu.Unlock()
	if fresh {
		return
	}
	_ = s.st.SeeDevice(name)
	if c, err := r.Cookie(deviceCookie); err == nil {
		setDeviceCookie(w, r, c.Value)
	}
}

// setDeviceCookie hands a device its token. The cookie is Secure when the device came over HTTPS, as
// through tailscale serve; the browser of this computer reaches the daemon over plain HTTP.
func setDeviceCookie(w http.ResponseWriter, r *http.Request, token string) {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name: deviceCookie, Value: token, Path: "/", MaxAge: int(cookieAge.Seconds()),
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode,
	})
}

func randomCode() (string, error) {
	b := make([]byte, codeLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)] // 256 is a multiple of 32: no bias
	}
	return string(b), nil
}

// pairCode hands out a code for one device. A new code for a name replaces the one before. A login code,
// for hc open, pairs the browser of this computer under a name no other device holds yet.
func (s *Server) pairCode(r *http.Request) (any, error) {
	data, err := body(r)
	if err != nil {
		return nil, err
	}
	name, _ := data["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || utf8.RuneCountInString(name) > 40 || strings.ContainsAny(name, "/\n\t") {
		return nil, fail(400, "Name the device in 1 to 40 characters, without a slash")
	}
	code, err := randomCode()
	if err != nil {
		return nil, err
	}
	s.pair.mu.Lock()
	defer s.pair.mu.Unlock()
	if s.pair.codes == nil {
		s.pair.codes = map[string]pending{}
	}
	for old, p := range s.pair.codes {
		if p.name == name {
			delete(s.pair.codes, old)
		}
	}
	login := truthy(data["login"])
	expires := time.Now().Add(codeTTL)
	if login {
		expires = time.Now().Add(loginTTL)
	}
	s.pair.codes[code], s.pair.wrong = pending{name: name, expires: expires, login: login}, 0
	return map[string]any{"code": code[:4] + "-" + code[4:], "name": name, "expires_at": float64(expires.Unix())}, nil
}

// pairDevice trades a code for a token the device keeps in its cookie. A code works once.
func (s *Server) pairDevice(w http.ResponseWriter, r *http.Request) {
	data, err := body(r)
	if err != nil {
		respond(w, nil, err)
		return
	}
	typed, _ := data["code"].(string)
	typed = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(typed))
	s.pair.mu.Lock()
	for code, p := range s.pair.codes {
		if time.Now().After(p.expires) {
			delete(s.pair.codes, code)
		}
	}
	p, found := s.pair.codes[typed]
	switch {
	case len(s.pair.codes) == 0:
		s.pair.mu.Unlock()
		respond(w, nil, fail(403, "No code is waiting: run hc pair on the computer"))
		return
	case !found:
		s.pair.wrong++
		if s.pair.wrong >= maxWrongCodes {
			s.pair.codes = nil // guessing stops here: a new code needs the computer
		}
		s.pair.mu.Unlock()
		respond(w, nil, fail(403, "Wrong code"))
		return
	}
	delete(s.pair.codes, typed)
	s.pair.mu.Unlock()
	// The page of hc open hands its code in at once: a browser already let in pairs nothing, and the code
	// is gone before anyone else could read it.
	if p.login && s.alreadyIn(r) {
		respond(w, map[string]string{"name": ""}, nil)
		return
	}
	name := p.name
	if p.login {
		if name, err = s.freeName(name); err != nil {
			respond(w, nil, err)
			return
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		respond(w, nil, err)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if err := s.st.PairDevice(name, token); err != nil {
		respond(w, nil, err)
		return
	}
	setDeviceCookie(w, r, token)
	respond(w, map[string]string{"name": name}, nil)
}

// alreadyIn tells whether a request reaches the board without a pairing: from a program of yours, or
// from a paired device.
func (s *Server) alreadyIn(r *http.Request) bool {
	if c, err := r.Cookie(deviceCookie); err == nil && c.Value != "" {
		if name, err := s.st.DeviceByToken(c.Value); err == nil && name != "" {
			return true
		}
	}
	return !forwarded(r) && s.yours(r)
}

// freeName is name, or name-2, name-3 and so on: the first no paired device holds.
func (s *Server) freeName(name string) (string, error) {
	devices, err := s.st.Devices()
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, d := range devices {
		taken[d.Name] = true
	}
	free := name
	for n := 2; taken[free]; n++ {
		free = fmt.Sprintf("%s-%d", name, n)
	}
	return free, nil
}

func (s *Server) listDevices(*http.Request) (any, error) { return s.st.Devices() }

func (s *Server) forgetDevice(r *http.Request) (any, error) {
	name := r.PathValue("name")
	found, err := s.st.ForgetDevice(name)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fail(404, "No paired device named %s", name)
	}
	return map[string]string{"name": name}, nil
}
