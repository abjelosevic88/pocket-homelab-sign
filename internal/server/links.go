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
