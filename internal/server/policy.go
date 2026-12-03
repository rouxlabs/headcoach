package server

import (
	"crypto/sha256"
	"encoding/base64"
	"regexp"
	"strings"
)

// pageScript finds the scripts of the page, the only ones it may run.
var pageScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// pagePolicy is the Content-Security-Policy of the board: its own scripts only, no image from another
// site, such as one an agent's markdown names, and no frame of another site around it.
var pagePolicy = policy(indexPage)

func policy(page []byte) string {
	sources := []string{}
	for _, m := range pageScript.FindAllSubmatch(page, -1) {
		sum := sha256.Sum256(m[1])
		sources = append(sources, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return "default-src 'self'; script-src " + strings.Join(sources, " ") + "; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; " +
		"frame-ancestors 'none'"
}
