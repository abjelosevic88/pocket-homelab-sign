package server

import (
	"net/http"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/notify"
)

func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, _ := s.store.GetSettings(ctx, actorID(ctx))
	n := notify.New(st.NotifyURL, st.NotifyFormat)
	if err := n.Send(ctx, notify.Message{Title: "Pocket Sign", Body: "Notifications work. You will hear here when someone signs, declines, or when everyone has signed.", Priority: "info", Tags: []string{"pen"}}); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
