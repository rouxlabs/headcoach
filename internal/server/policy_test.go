package server

import (
	"crypto/sha256"
	"encoding/base64"
	"regexp"
	"strings"
	"testing"
)

var regexpInlineHandler = regexp.MustCompile(`<[^>]*\son[a-z]+=`)

// The board runs its own scripts only, loads no image from another site, and no site frames it.
func TestThePageKeepsToItself(t *testing.T) {
	f := newFixture(t)
	res := f.do("GET", "/", nil)
	if res.status != 200 || res.header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("%d, X-Frame-Options %q", res.status, res.header.Get("X-Frame-Options"))
	}
	csp := res.header.Get("Content-Security-Policy")
	for _, want := range []string{"frame-ancestors 'none'", "img-src 'self' data:", "object-src 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("policy lacks %q: %s", want, csp)
		}
	}
	// Each script of the page is allowed by its hash, and no other.
	scripts := pageScript.FindAllSubmatch(indexPage, -1)
	scriptSrc, _, _ := strings.Cut(csp[strings.Index(csp, "script-src"):], ";")
	if len(scripts) == 0 || strings.Count(scriptSrc, "'sha256-") != len(scripts) || strings.Contains(scriptSrc, "unsafe") {
		t.Errorf("%d scripts, policy %s", len(scripts), csp)
	}
	for _, m := range scripts {
		sum := sha256.Sum256(m[1])
		if !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
			t.Errorf("a script of the page is not allowed: %.60q", m[1])
		}
	}
	// The page has no inline handler, which a hash cannot allow.
	if handler := regexpInlineHandler.Find(indexPage); handler != nil {
		t.Errorf("inline handler %q", handler)
	}
}

func TestThePageEscapesTaskIDsInItsHTML(t *testing.T) {
	// An id is safe by its shape today: the page escapes it all the same, as every other field.
	for _, m := range regexp.MustCompile("[^`/]\\$\\{t\\.(id|short)\\}").FindAllString(string(indexPage), -1) {
		t.Errorf("the page puts a task id in its HTML unescaped: %s", m)
	}
}
