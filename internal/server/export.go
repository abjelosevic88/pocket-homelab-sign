package server

import (
	"context"
	"net/http"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// exportDoc is the JSON export of one person's data.
type exportDoc struct {
	App      string `json:"app"`
	Version  string `json:"version"`
	Exported string `json:"exported_at"`
}

func (s *Server) export(ctx context.Context, uid int64) exportDoc {
	return exportDoc{App: "pocket-sign", Version: Version, Exported: store.Now()}
}

func (s *Server) handleExportJSON(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Disposition", `attachment; filename="pocket-sign-export.json"`)
	writeJSON(w, http.StatusOK, s.export(r.Context(), actorID(r.Context())))
}

func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusNotImplemented, "not yet")
}

func (s *Server) handleImportJSON(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusNotImplemented, "not yet")
}
