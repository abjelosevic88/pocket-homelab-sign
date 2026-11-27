package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// Pocket Core app links (docs/links.md in pocket-homelab-core), Sign as
// the target: another Pocket app the person allowed in Core may act here for
// them with a pcx_ token, only within these scopes. Every route not listed
// in linkRoutes stays closed to it (403).

var linkOffers = []core.Offer{
	{Scope: "signing:read", Name: "See your documents for signing", Description: "See what you sent for signing and who signed it, what waits for your signature, the history of each document and the signed PDFs — for your journal, dashboards and Pocket AI."},
	{Scope: "signing:write", Name: "Send documents for signing", Description: "Send a PDF (or one of your templates) to people to sign, remind them and cancel it. It may change only the documents that app sent itself."},
}

// portable is what Pocket Move may copy out and bring in for a person
// (docs/move.md in pocket-homelab-core); Register adds move:export/import.
// Signed documents are records: the import keeps every PDF byte for byte
// (checked against its checksum) with its audit trail, and a document that
// was still out for signatures comes in voided, never to be signed again.
var portable = &core.Portable{
	Exports: []core.PortableExport{
		{Path: "/api/v1/export.json", File: "sign.json", Kind: core.KindPocket, Title: "Your documents and templates with the original and signed PDFs, who signed when, the audit trail and your saved signatures"},
		{Path: "/api/v1/export.csv", File: "documents.csv", Kind: core.KindCSV, Title: "Your documents as a table: who signed, when, and the signed PDF's checksum"},
	},
	Imports: []core.PortableImport{
		{Path: "/api/v1/import", Kind: core.KindPocket, ContentType: "application/json", MaxBytes: 512 << 20, Title: "Adds the documents, templates and saved signatures from another box as records: signed PDFs and audit trails are kept unchanged; documents still out for signatures come in voided; what you already have is left alone"},
	},
}

// capabilities is what Pocket Search, Pocket Day and Pocket Hub may ask Sign
// (docs/capabilities.md in pocket-homelab-core; capabilities.go). Register
// adds the pocket:* offers; each opens its one route and nothing else. They
// only read: nothing is sent, reminded, cancelled or signed through them, and
// a quick line typed elsewhere has nothing to become here (a document needs a PDF).
var capabilities = core.Capabilities{
	Search: &core.Searchable{What: "Your documents for signing by title or who signs them, what others sent you to sign, and your templates",
		Kinds: []string{"document", "template"}, Bangs: []string{"sign", "contract"}},
	Day: &core.DayFeed{Label: "Sign", One: "document", Many: "documents",
		What: "Documents you sent, who signed them, the ones everyone signed, what you signed yourself and the last days to sign"},
	Widget: &core.Widget{Title: "Signatures", What: "What waits for your signature, what waits on others, and what was signed lately"},
}

type linkRoute struct {
	methods string
	path    *regexp.Regexp
	scope   string // "" = any linked app
}

var linkRoutes = []linkRoute{
	{"GET", regexp.MustCompile(`^/api/v1/auth/me$`), ""},
	{"GET", regexp.MustCompile(`^/api/v1/(overview|summary|documents|templates|inbox|activity|search|stats|day/\d{4}-\d{2}-\d{2})$`), "signing:read"},
	{"GET", regexp.MustCompile(`^/api/v1/documents/\d+(/audit|/pdf|/signed\.pdf|/certificate\.pdf)?$`), "signing:read"},
	{"POST", regexp.MustCompile(`^/api/v1/documents$`), "signing:write"},
	{"POST", regexp.MustCompile(`^/api/v1/documents/\d+/(send|remind|void)$`), "signing:write"},
	{"POST", regexp.MustCompile(`^/api/v1/templates/\d+/use$`), "signing:write"},
}

var errLinkScope = errors.New("outside the link's scope")

// linkAllows reports whether a link token with these scopes may make this request.
func linkAllows(scopes []string, r *http.Request) bool {
	if portable.LinkAllows(scopes, r) || capabilities.LinkAllows(scopes, r) {
		return true
	}
	for _, lr := range linkRoutes {
		if !strings.Contains(" "+lr.methods+" ", " "+r.Method+" ") || !lr.path.MatchString(r.URL.Path) {
			continue
		}
		if lr.scope == "" {
			return true
		}
		for _, sc := range scopes {
			if sc == lr.scope {
				return true
			}
		}
	}
	return false
}

// linkUser validates a pcx_ token, checks the route against its scopes and
// maps it to the person it acts for. The second value is the acting app's slug.
func (s *Server) linkUser(ctx context.Context, tok string, r *http.Request) (*store.User, string, error) {
	in, err := s.core.Introspect(ctx, tok)
	if err != nil {
		return nil, "", err
	}
	if !in.Active || !in.Delegated() || in.Audience != "sign" || in.User == nil || in.User.Email == "" || in.App == nil || in.App.Slug == "" {
		return nil, "", http.ErrNoCookie
	}
	if !linkAllows(strings.Fields(in.Scope), r) {
		return nil, "", errLinkScope
	}
	u, err := s.coreIdentityUser(ctx, in)
	return u, in.App.Slug, err
}

const linkAppKey ctxKey = 2

// linkApp is the acting app's slug when the request came in on a link token.
func linkApp(ctx context.Context) string {
	a, _ := ctx.Value(linkAppKey).(string)
	return a
}
