package server

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// fromPhone sends a request the way tailscale serve forwards one from another machine.
func (f *fixture) fromPhone(method, path string, body any, headers ...string) response {
	f.t.Helper()
	return f.do(method, path, body, append([]string{"Host", "board.example.ts.net", "X-Forwarded-For", "100.64.0.9",
		"X-Forwarded-Proto", "https", "Authorization", ""}, headers...)...)
}

// pairPhone pairs a device and returns its cookie.
func (f *fixture) pairPhone(name string) string {
	f.t.Helper()
	code := f.post("/api/pair/code", obj{"name": name})
	if code.status != 200 {
		f.t.Fatalf("code: %d %s", code.status, code.raw)
	}
	res := f.fromPhone("POST", "/api/pair", obj{"code": strings.ToLower(code.str("code"))})
	if res.status != 200 {
		f.t.Fatalf("pair: %d %s", res.status, res.raw)
	}
	cookie := res.header.Get("Set-Cookie")
	for _, want := range []string{"hc_device=", "HttpOnly", "Secure", "SameSite=Strict", "Max-Age="} {
		if !strings.Contains(cookie, want) {
			f.t.Errorf("cookie %q lacks %s", cookie, want)
		}
	}
	return strings.Split(cookie, ";")[0]
}

func TestRemoteNeedsAPairedDevice(t *testing.T) {
	f := newFixture(t)

	// Nothing of the board without pairing, whatever Host the client claims.
	for _, extra := range [][]string{nil, {"Host", "127.0.0.1"}, {"Host", "localhost:7337"}} {
		if res := f.fromPhone("GET", "/api/tasks", nil, extra...); res.status != http.StatusUnauthorized && res.status != http.StatusForbidden {
			t.Errorf("%v: %d", extra, res.status)
		}
	}
	if res := f.do("GET", "/api/tasks", nil, "Host", "board.example.ts.net", "Tailscale-User-Login", "someone@example.com", "Authorization", ""); res.status != http.StatusUnauthorized {
		t.Errorf("tailscale header alone: %d", res.status)
	}
	// Straight to the port, when host is not loopback: no proxy header, a local Host, still no board.
	f.cfg.Host = "100.64.0.1"
	for _, host := range []string{"127.0.0.1", "100.64.0.1:7337"} {
		if res := f.do("GET", "/api/tasks", nil, "Host", host, "RemoteAddr", "100.64.0.9:41000", "Authorization", ""); res.status != http.StatusUnauthorized {
			t.Errorf("direct with Host %s: %d", host, res.status)
		}
	}
	f.cfg.Host = "127.0.0.1"
	// A rebound website: its own name, a proxy header it added itself.
	if res := f.do("POST", "/api/pair", obj{"code": "x"}, "Host", "evil.example:7337", "X-Forwarded-For", "1.2.3.4", "Origin", "http://evil.example:7337"); res.status != http.StatusForbidden || !strings.Contains(res.str("error"), "Unknown host") {
		t.Errorf("rebinding: %d %s", res.status, res.raw)
	}
	// The page and what installs it load, so the page can ask for the code.
	for _, path := range []string{"/", "/manifest.webmanifest", "/icon.svg", "/icon-192.png", "/icon-512.png"} {
		res := f.fromPhone("GET", path, nil)
		if res.status != 200 {
			t.Errorf("%s: %d", path, res.status)
		}
		if res.header.Get("X-Content-Type-Options") != "nosniff" || res.header.Get("Content-Security-Policy") == "" {
			t.Errorf("%s comes without nosniff or a policy: %v", path, res.header)
		}
	}
	// Hooks and the pairing of devices stay on the computer, even for a paired device.
	cookie := f.pairPhone("phone")
	for _, r := range [][2]string{{"POST", "/api/hook"}, {"POST", "/api/status"}, {"POST", "/api/pair/code"}, {"GET", "/api/devices"}, {"DELETE", "/api/devices/phone"}} {
		if res := f.fromPhone(r[0], r[1], obj{"name": "x"}, "Cookie", cookie); res.status != http.StatusForbidden {
			t.Errorf("%s %s: %d", r[0], r[1], res.status)
		}
	}
	// A paired device reaches the board; another origin still does not.
	if res := f.fromPhone("GET", "/api/tasks", nil, "Cookie", cookie); res.status != 200 {
		t.Errorf("paired: %d %s", res.status, res.raw)
	}
	if res := f.fromPhone("GET", "/api/tasks", nil, "Cookie", cookie, "Origin", "https://evil.example"); res.status != http.StatusForbidden {
		t.Errorf("other origin: %d", res.status)
	}
	if res := f.fromPhone("GET", "/api/tasks", nil, "Cookie", "hc_device=forged"); res.status != http.StatusUnauthorized {
		t.Errorf("forged token: %d", res.status)
	}

	// Unpaired from the computer, the device is out.
	devices := f.get("/api/devices")
	if !strings.Contains(string(devices.raw), `"name":"phone"`) || strings.Contains(string(devices.raw), "hc_device") {
		t.Errorf("devices: %s", devices.raw)
	}
	if res := f.do("DELETE", "/api/devices/phone", nil); res.status != 200 {
		t.Errorf("rm: %d", res.status)
	}
	if res := f.fromPhone("GET", "/api/tasks", nil, "Cookie", cookie); res.status != http.StatusUnauthorized {
		t.Errorf("after rm: %d", res.status)
	}
	if res := f.do("DELETE", "/api/devices/phone", nil); res.status != 404 {
		t.Errorf("rm twice: %d", res.status)
	}
}

func TestPairCodes(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{" ", ".", "..", "a/b", strings.Repeat("x", 41)} {
		if res := f.post("/api/pair/code", obj{"name": name}); res.status != 400 {
			t.Errorf("name %q: %d", name, res.status)
		}
	}
	if res := f.fromPhone("POST", "/api/pair", obj{"code": "AAAA-AAAA"}); res.status != 403 || !strings.Contains(res.str("error"), "No code is waiting") {
		t.Errorf("no code: %d %s", res.status, res.raw)
	}

	// A code works once.
	code := f.post("/api/pair/code", obj{"name": "phone"}).str("code")
	if len(code) != 9 || code[4] != '-' {
		t.Fatalf("code %q", code)
	}
	if res := f.fromPhone("POST", "/api/pair", obj{"code": code}); res.status != 200 {
		t.Fatalf("pair: %d", res.status)
	}
	if res := f.fromPhone("POST", "/api/pair", obj{"code": code}); res.status != 403 {
		t.Errorf("reused: %d", res.status)
	}

	// Five wrong codes and the right one no longer works.
	code = f.post("/api/pair/code", obj{"name": "tablet"}).str("code")
	for i := 0; i < maxWrongCodes; i++ {
		if res := f.fromPhone("POST", "/api/pair", obj{"code": "2222-2222"}); res.status != 403 {
			t.Errorf("wrong %d: %d", i, res.status)
		}
	}
	if res := f.fromPhone("POST", "/api/pair", obj{"code": code}); res.status != 403 {
		t.Errorf("after guessing: %d", res.status)
	}

	// A name is counted in characters, not bytes.
	if res := f.post("/api/pair/code", obj{"name": strings.Repeat("📱", 20)}); res.status != 200 {
		t.Errorf("multibyte name: %d %s", res.status, res.raw)
	}

	// An expired code does not work.
	code = f.post("/api/pair/code", obj{"name": "tablet"}).str("code")
	for c, p := range f.srv.pair.codes {
		p.expires = time.Now().Add(-time.Second)
		f.srv.pair.codes[c] = p
	}
	if res := f.fromPhone("POST", "/api/pair", obj{"code": code}); res.status != 403 {
		t.Errorf("expired: %d", res.status)
	}
}

func TestLocalClientsNeedTheToken(t *testing.T) {
	f := newFixture(t)

	// On loopback, without a proxy header, with a local Host: nothing of the board without the token.
	for _, token := range []string{"", "Bearer wrong", "Bearer " + testToken + "x", testToken} {
		if res := f.do("GET", "/api/tasks", nil, "Authorization", token); res.status != http.StatusUnauthorized {
			t.Errorf("token %q: %d %s", token, res.status, res.raw)
		}
		for _, r := range [][2]string{{"POST", "/api/hook"}, {"POST", "/api/status"}, {"POST", "/api/pair/code"}, {"GET", "/api/devices"}} {
			if res := f.do(r[0], r[1], obj{"name": "x"}, "Authorization", token); res.status != http.StatusForbidden {
				t.Errorf("token %q, %s %s: %d", token, r[0], r[1], res.status)
			}
		}
	}
	// An hc that sends no token hears why.
	res := f.do("GET", "/api/tasks", nil, "Authorization", "", "User-Agent", "Go-http-client/1.1")
	if res.status != http.StatusUnauthorized || !strings.Contains(res.str("error"), "token") {
		t.Errorf("old hc: %d %s", res.status, res.raw)
	}
	// The page still loads, to log in.
	if res := f.do("GET", "/", nil, "Authorization", ""); res.status != 200 {
		t.Errorf("page: %d", res.status)
	}
	// A daemon without a token lets no client in on its word alone.
	f.srv.Token = ""
	if res := f.do("GET", "/api/tasks", nil, "Authorization", "Bearer "); res.status != http.StatusUnauthorized {
		t.Errorf("empty token: %d", res.status)
	}
}

func TestOpenLogsThisBrowserIn(t *testing.T) {
	f := newFixture(t)
	local := func(method, path string, body any, headers ...string) response {
		return f.do(method, path, body, append([]string{"Authorization", ""}, headers...)...)
	}

	// hc open's code waits beside the one hc pair handed out: neither cancels the other.
	phone := f.post("/api/pair/code", obj{"name": "phone"}).str("code")
	var cookies []string
	for i := 0; i < 2; i++ {
		code := f.post("/api/pair/code", obj{"name": "browser", "login": true}).str("code")
		res := local("POST", "/api/pair", obj{"code": code})
		if res.status != 200 {
			t.Fatalf("login %d: %d %s", i, res.status, res.raw)
		}
		cookie := res.header.Get("Set-Cookie")
		// Over plain HTTP on loopback, a Secure cookie would not come back.
		if !strings.Contains(cookie, "HttpOnly") || strings.Contains(cookie, "Secure") {
			t.Errorf("cookie %q", cookie)
		}
		cookies = append(cookies, strings.Split(cookie, ";")[0])
	}
	if res := f.fromPhone("POST", "/api/pair", obj{"code": phone}); res.status != 200 {
		t.Errorf("phone after two logins: %d %s", res.status, res.raw)
	}
	// Two browsers, two devices: the second login does not log the first out.
	devices := string(f.get("/api/devices").raw)
	for _, name := range []string{`"browser"`, `"browser-2"`, `"phone"`} {
		if !strings.Contains(devices, name) {
			t.Errorf("devices lack %s: %s", name, devices)
		}
	}
	for _, cookie := range cookies {
		if res := local("GET", "/api/tasks", nil, "Cookie", cookie); res.status != 200 {
			t.Errorf("%s: %d", cookie, res.status)
		}
		// A logged-in browser is a paired device: no hooks, no pairing.
		if res := local("POST", "/api/pair/code", obj{"name": "x"}, "Cookie", cookie); res.status != http.StatusForbidden {
			t.Errorf("%s pairs: %d", cookie, res.status)
		}
	}
	// A login code lives a minute: the browser hc open starts uses it at once.
	f.post("/api/pair/code", obj{"name": "browser", "login": true})
	f.srv.pair.mu.Lock()
	for _, p := range f.srv.pair.codes {
		if p.login && time.Until(p.expires) > loginTTL {
			t.Errorf("a login code lives until %v", p.expires)
		}
	}
	f.srv.pair.mu.Unlock()
}

// The page of hc open hands its code in even when the daemon already lets the browser in: the code is
// spent, and nothing is paired.
func TestOpenSpendsTheCodeOfABrowserAlreadyIn(t *testing.T) {
	f := newFixture(t)
	f.srv.PeerIsYou = func(client, server string) bool { return true }
	code := f.post("/api/pair/code", obj{"name": "browser", "login": true}).str("code")
	res := f.do("POST", "/api/pair", obj{"code": code}, "Authorization", "")
	if res.status != 200 || res.str("name") != "" || res.header.Get("Set-Cookie") != "" {
		t.Errorf("login of a browser already in: %d %s %q", res.status, res.raw, res.header.Get("Set-Cookie"))
	}
	if res := f.do("POST", "/api/pair", obj{"code": code}, "Authorization", ""); res.status != http.StatusForbidden {
		t.Errorf("the code worked twice: %d", res.status)
	}
	// A paired browser that hc open opens again stays the one device.
	f.srv.PeerIsYou = func(client, server string) bool { return false }
	cookie := strings.Split(f.do("POST", "/api/pair", obj{"code": f.post("/api/pair/code", obj{"name": "browser", "login": true}).str("code")},
		"Authorization", "").header.Get("Set-Cookie"), ";")[0]
	again := f.post("/api/pair/code", obj{"name": "browser", "login": true}).str("code")
	if res := f.do("POST", "/api/pair", obj{"code": again}, "Authorization", "", "Cookie", cookie); res.status != 200 || res.str("name") != "" {
		t.Errorf("second login: %d %s", res.status, res.raw)
	}
	if devices := string(f.get("/api/devices").raw); strings.Count(devices, `"name"`) != 1 {
		t.Errorf("devices %s", devices)
	}
}

// The token stays on this computer: through a proxy it opens nothing, as a request from another device.
func TestTheTokenDoesNotPassAProxy(t *testing.T) {
	f := newFixture(t)
	for _, h := range [][]string{{"X-Forwarded-For", "100.64.0.9"}, {"Host", "board.example.ts.net", "Tailscale-User-Login", "x@example.com"}} {
		if res := f.do("GET", "/api/tasks", nil, h...); res.status != http.StatusUnauthorized {
			t.Errorf("%v: %d", h, res.status)
		}
		if res := f.do("POST", "/api/pair/code", obj{"name": "x"}, h...); res.status != http.StatusForbidden {
			t.Errorf("%v pairs: %d", h, res.status)
		}
	}
}

func TestRandomCode(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		c, err := randomCode()
		if err != nil || len(c) != codeLength || strings.Trim(c, codeAlphabet) != "" || seen[c] {
			t.Fatalf("code %q, %v", c, err)
		}
		seen[c] = true
	}
}
