package httpsrv

import (
	_ "embed"
	"net/http"

	"github.com/swaggest/swgui/v5emb"
)

// Paths the documentation is served under. docsPath is a subtree pattern and
// has to keep its trailing slash: swgui builds its asset URLs relative to the
// base path it is given, so mounting it on a bare "/docs" would have the
// browser ask for "/swagger-ui.css" at the root.
const (
	openapiPath = "/openapi.yaml"
	docsPath    = "/docs/"
)

const mimeYAML = "application/yaml"

//go:embed openapidoc/openapi.yaml
var openapiSpec []byte

func openapiHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", mimeYAML)
		_, _ = w.Write(openapiSpec)
	}
}

// docsHandler serves the Swagger UI, pointed at openapiPath. The UI's assets
// are embedded in the binary rather than fetched from a CDN, so the docs work
// on a host with no outbound internet access.
func docsHandler() http.Handler {
	return v5emb.New("Ledger Beetle", openapiPath, docsPath)
}

// docsRedirectHandler sends the bare "/docs" to the subtree docsPath is
// registered under, which would otherwise be a 404. 308 rather than 301 so the
// method is preserved and the redirect is not cached as permanently rewritable
// by intermediaries that predate it.
func docsRedirectHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, docsPath, http.StatusPermanentRedirect)
	}
}
