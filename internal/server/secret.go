package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- the box secret: signing links, template links, unlock tickets ----
//
// DATA_DIR/secret.key holds 32 random bytes made on first start. A signing
// link is HMAC(secret, "r:<id>:<nonce>") — never stored, only its sha256 —
// so the owner can always see a person's link again, and a new nonce makes a
// new link (the old one stops working).

var secretMu sync.Mutex

// loadSecret reads (or makes) DATA_DIR/secret.key.
func (s *Server) loadSecret() error {
	secretMu.Lock()
	defer secretMu.Unlock()
	if len(s.secret) == 32 {
		return nil
	}
	path := filepath.Join(s.cfg.DataDir, "secret.key")
	if b, err := os.ReadFile(path); err == nil {
		if len(b) != 32 {
			return fmt.Errorf("%s is %d bytes, want 32 (remove it to make a new one: every signing link changes)", path, len(b))
		}
		s.secret = b
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	if err := os.MkdirAll(s.cfg.DataDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return err
	}
	s.secret = b
	return nil
}

func (s *Server) mac(msg string) []byte {
	if len(s.secret) != 32 {
		if err := s.loadSecret(); err != nil {
			panic("pocket sign: no secret key: " + err.Error())
		}
	}
	h := hmac.New(sha256.New, s.secret)
	h.Write([]byte(msg))
	return h.Sum(nil)
}

var b64 = base64.RawURLEncoding

// newNonce is 16 random bytes, hex.
func newNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// tokenHash is how a link token is stored and looked up.
func tokenHash(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// recipientToken is the secret part of a person's signing link ("" before it was sent).
func (s *Server) recipientToken(r *store.Recipient) string {
	if r == nil || r.Nonce == "" {
		return ""
	}
	return b64.EncodeToString(s.mac(fmt.Sprintf("r:%d:%s", r.ID, r.Nonce)))
}

// newLink gives a person a fresh link (nonce + token hash); the caller saves r.
func (s *Server) newLink(r *store.Recipient) {
	r.Nonce = newNonce()
	r.TokenHash = tokenHash(s.recipientToken(r))
}

// recipientLink is the address a person opens to sign.
func (s *Server) recipientLink(r *store.Recipient) string {
	tok := s.recipientToken(r)
	if tok == "" {
		return ""
	}
	return strings.TrimRight(s.cfg.SigningBase(), "/") + "/s/" + tok
}

// templateToken is the secret of a template's public link ("" = off).
func (s *Server) templateToken(d *store.Document) string {
	if d == nil || d.DirectNonce == "" {
		return ""
	}
	return b64.EncodeToString(s.mac(fmt.Sprintf("t:%d:%s", d.ID, d.DirectNonce)))
}

// templateLink is a template's public link ("" = off).
func (s *Server) templateLink(d *store.Document) string {
	tok := s.templateToken(d)
	if tok == "" {
		return ""
	}
	return strings.TrimRight(s.cfg.SigningBase(), "/") + "/t/" + tok
}

// documentPage is the owner's page for a document in this app.
func (s *Server) documentPage(d *store.Document) string {
	if d == nil {
		return ""
	}
	if d.Kind == "template" {
		return strings.TrimRight(s.cfg.BaseURL, "/") + "/templates/" + itoa(d.ID) + "/edit"
	}
	return strings.TrimRight(s.cfg.BaseURL, "/") + "/documents/" + itoa(d.ID)
}

// inboxPage is where someone with an account here signs in the app.
func (s *Server) inboxPage(r *store.Recipient) string {
	if r == nil {
		return ""
	}
	return strings.TrimRight(s.cfg.BaseURL, "/") + "/inbox/" + itoa(r.ID)
}

// ---- unlock tickets ----
//
// After the right access code (and/or emailed code) the page gets a ticket
// "<rid>.<unix expiry>.<mac>" it sends back in X-Sign-Ticket; it dies with
// the link (the nonce is in the MAC) and after 12 hours.

const ticketTTL = 12 * time.Hour

func (s *Server) ticket(r *store.Recipient, exp time.Time) string {
	e := strconv.FormatInt(exp.Unix(), 10)
	m := b64.EncodeToString(s.mac(fmt.Sprintf("k:%d:%s:%s", r.ID, r.Nonce, e))[:18])
	return fmt.Sprintf("%d.%s.%s", r.ID, e, m)
}

func (s *Server) ticketOK(r *store.Recipient, t string) bool {
	parts := strings.Split(t, ".")
	if len(parts) != 3 || parts[0] != itoa(r.ID) {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	want := s.ticket(r, time.Unix(exp, 0))
	return hmac.Equal([]byte(want), []byte(t))
}
