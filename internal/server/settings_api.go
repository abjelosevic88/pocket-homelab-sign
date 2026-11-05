package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-sign/internal/store"
)

// ---- settings ----

func mask(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••"
	}
	return s[:4] + "••••" + s[len(s)-4:]
}

// publicSettings is what one person sees: their settings with the secrets
// masked and, per Pocket app, the mode in effect (<app>_mode), whether it
// works and how (<app>_via: core | direct | "") and why not (<app>_detail).
func (s *Server) publicSettings(ctx context.Context, u *store.User, st store.Settings) map[string]any {
	out := map[string]any{
		"core_configured": s.core.Configured(), "core_registered": s.coreStatus()["registered"],
		"title": st.Title, "seal_name": st.SealName, "date_format": st.DateFormat, "time_format": st.TimeFormat, "week_start": st.WeekStart,
		"default_expiry_days": st.DefaultExpiryDays, "default_remind_every": st.DefaultRemindEvery, "default_order": st.DefaultOrder,
		"default_certificate": st.DefaultCertificate, "copy_me": st.CopyMe, "sender_name": st.SenderName,
		"email_via": s.emailVia(st), "mail_from": st.MailFrom,
		"smtp_host": st.SMTPHost, "smtp_port": st.SMTPPort, "smtp_user": st.SMTPUser, "smtp_password": mask(st.SMTPPassword),
		"smtp_from": st.SMTPFrom, "smtp_from_name": st.SMTPFromName, "smtp_tls": st.SMTPTLS, "smtp_configured": st.SMTPHost != "",
		"attach_signed": st.AttachSigned,
		"notify_opened": st.NotifyOpened, "notify_signed": st.NotifySigned, "notify_completed": st.NotifyCompleted,
		"notify_declined": st.NotifyDeclined, "notify_expired": st.NotifyExpired,
		"notify_url": st.NotifyURL, "notify_format": st.NotifyFormat, "notify_configured": st.NotifyURL != "",
		"documents_auto": st.DocumentsAuto, "documents_tags": st.DocumentsTags, "files_auto": st.FilesAuto, "files_folder": st.FilesFolder,
		"tasks_inbox": st.TasksInbox, "tasks_followup": st.TasksFollowup,
		"ai_provider": st.AIProvider, "ai_pocket_model": st.AIPocketModel, "openai_api_key": mask(st.OpenAIKey), "openai_model": st.OpenAIModel, "openai_base_url": st.OpenAIBaseURL,
		"setup_complete": st.SetupComplete, "base_url": s.cfg.BaseURL, "signing_url": s.cfg.SigningBase(), "public_listener": s.cfg.PublicPort > 0,
	}
	for _, a := range pocketApps {
		mode, via, detail := s.connStatus(ctx, u, st, a)
		out[a.slug+"_mode"], out[a.slug+"_via"], out[a.slug+"_detail"] = mode, via, detail
		out[a.slug+"_configured"] = via != ""
		_, url, token, public := connSettings(st, a)
		out[a.slug+"_url"], out[a.slug+"_token"], out[a.slug+"_public_url"] = url, mask(token), public
		if public == "" && via != "" {
			public = s.resolvePublic(ctx, a.slug)
		}
		out[a.slug+"_open_url"] = public
	}
	return out
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.GetSettings(r.Context(), actorID(r.Context()))
	if err != nil {
		s.fail(w, err, "settings")
		return
	}
	writeJSON(w, http.StatusOK, s.publicSettings(r.Context(), userFrom(r.Context()), st))
}

// handlePutSettings saves the caller's personal settings. The box-wide title
// is only taken from an admin.
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	me := userFrom(r.Context())
	isAdmin := me.Role == "admin"
	cur, err := s.store.GetSettings(r.Context(), me.ID)
	if err != nil {
		s.fail(w, err, "settings")
		return
	}
	raw := map[string]any{}
	var in store.Settings
	keys, err := decodeKeys(r, &raw)
	if err != nil || remarshal(raw, &in) != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	bad := func(msg string) { writeErr(w, http.StatusBadRequest, msg) }
	if keys["title"] && isAdmin {
		cur.Title = strings.TrimSpace(in.Title)
		if cur.Title == "" {
			cur.Title = store.DefaultTitle
		}
	}
	if keys["date_format"] {
		cur.DateFormat = in.DateFormat
	}
	if keys["time_format"] {
		cur.TimeFormat = in.TimeFormat
	}
	if keys["week_start"] && (in.WeekStart == 1 || in.WeekStart == 7 || in.WeekStart == 6) {
		cur.WeekStart = in.WeekStart
	}
	intIn := func(k string, dst *int, v, lo, hi int, msg string) bool {
		if !keys[k] {
			return true
		}
		if v < lo || v > hi {
			bad(msg)
			return false
		}
		*dst = v
		return true
	}
	if !intIn("default_expiry_days", &cur.DefaultExpiryDays, in.DefaultExpiryDays, 0, 365, "links last 0 (forever) to 365 days") ||
		!intIn("default_remind_every", &cur.DefaultRemindEvery, in.DefaultRemindEvery, 0, 30, "remind every 0 (never) to 30 days") ||
		!intIn("smtp_port", &cur.SMTPPort, in.SMTPPort, 1, 65535, "the port is 1 to 65535") {
		return
	}
	secret := func(k string, dst *string, v string) {
		if keys[k] && !strings.Contains(v, "••") {
			*dst = strings.TrimSpace(v)
		}
	}
	url := func(k string, dst *string, v string) {
		if keys[k] {
			*dst = strings.TrimRight(strings.TrimSpace(v), "/")
		}
	}
	text := func(k string, dst *string, v string) {
		if keys[k] {
			*dst = strings.TrimSpace(v)
		}
	}
	boolIn := func(k string, dst *bool, v bool) {
		if keys[k] {
			*dst = v
		}
	}
	oneOf := func(k string, dst *string, v string, allowed ...string) bool {
		if !keys[k] {
			return true
		}
		for _, a := range allowed {
			if v == a {
				*dst = v
				return true
			}
		}
		bad(k + " must be one of " + strings.Join(allowed, ", "))
		return false
	}
	if keys["seal_name"] && isAdmin {
		cur.SealName = strings.TrimSpace(in.SealName)
		if cur.SealName == "" {
			cur.SealName = "Pocket Sign"
		}
	}
	if !oneOf("default_order", &cur.DefaultOrder, in.DefaultOrder, "parallel", "sequential") ||
		!oneOf("email_via", &cur.EmailVia, in.EmailVia, "mail", "smtp", "none") ||
		!oneOf("smtp_tls", &cur.SMTPTLS, in.SMTPTLS, "starttls", "tls", "none") {
		return
	}
	boolIn("default_certificate", &cur.DefaultCertificate, in.DefaultCertificate)
	boolIn("copy_me", &cur.CopyMe, in.CopyMe)
	text("sender_name", &cur.SenderName, in.SenderName)
	text("mail_from", &cur.MailFrom, in.MailFrom)
	text("smtp_host", &cur.SMTPHost, in.SMTPHost)
	text("smtp_user", &cur.SMTPUser, in.SMTPUser)
	secret("smtp_password", &cur.SMTPPassword, in.SMTPPassword)
	text("smtp_from", &cur.SMTPFrom, in.SMTPFrom)
	text("smtp_from_name", &cur.SMTPFromName, in.SMTPFromName)
	boolIn("attach_signed", &cur.AttachSigned, in.AttachSigned)
	boolIn("notify_opened", &cur.NotifyOpened, in.NotifyOpened)
	boolIn("notify_signed", &cur.NotifySigned, in.NotifySigned)
	boolIn("notify_completed", &cur.NotifyCompleted, in.NotifyCompleted)
	boolIn("notify_declined", &cur.NotifyDeclined, in.NotifyDeclined)
	boolIn("notify_expired", &cur.NotifyExpired, in.NotifyExpired)
	text("notify_url", &cur.NotifyURL, in.NotifyURL)
	if keys["notify_format"] && in.NotifyFormat != "" {
		cur.NotifyFormat = in.NotifyFormat
	}
	boolIn("documents_auto", &cur.DocumentsAuto, in.DocumentsAuto)
	text("documents_tags", &cur.DocumentsTags, in.DocumentsTags)
	boolIn("files_auto", &cur.FilesAuto, in.FilesAuto)
	text("files_folder", &cur.FilesFolder, strings.Trim(in.FilesFolder, "/ "))
	boolIn("tasks_inbox", &cur.TasksInbox, in.TasksInbox)
	boolIn("tasks_followup", &cur.TasksFollowup, in.TasksFollowup)
	// each Pocket app: mode, URL, token, public URL
	inMap := map[string]string{}
	for k, v := range raw {
		if sv, ok := v.(string); ok {
			inMap[k] = sv
		}
	}
	for _, a := range pocketApps {
		mode, u, tok, pub := connFields(&cur, a.slug)
		if v := inMap[a.slug+"_mode"]; keys[a.slug+"_mode"] && (v == modeCore || v == modeDirect || v == modeOff) {
			*mode = v
		}
		url(a.slug+"_url", u, inMap[a.slug+"_url"])
		secret(a.slug+"_token", tok, inMap[a.slug+"_token"])
		url(a.slug+"_public_url", pub, inMap[a.slug+"_public_url"])
	}
	if keys["ai_provider"] {
		if !validAIProvider(in.AIProvider) {
			bad("AI is automatic, Pocket AI or OpenAI")
			return
		}
		cur.AIProvider = in.AIProvider
	}
	if keys["ai_pocket_model"] {
		if !validPocketModel(in.AIPocketModel) {
			bad("unknown model")
			return
		}
		cur.AIPocketModel = in.AIPocketModel
	}
	secret("openai_api_key", &cur.OpenAIKey, in.OpenAIKey)
	text("openai_model", &cur.OpenAIModel, in.OpenAIModel)
	url("openai_base_url", &cur.OpenAIBaseURL, in.OpenAIBaseURL)
	if err := s.store.SaveUserSettings(r.Context(), me.ID, cur); err != nil {
		s.fail(w, err, "save settings")
		return
	}
	if isAdmin && (keys["title"] || keys["seal_name"]) {
		if err := s.store.SaveBoxSettings(r.Context(), cur); err != nil {
			s.fail(w, err, "save settings")
			return
		}
	}
	for _, k := range modeKeys {
		if keys[k] {
			s.reportModesSoon()
			break
		}
	}
	writeJSON(w, http.StatusOK, s.publicSettings(r.Context(), me, cur))
}

// ---- system / backup / export ----

func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	var size int64
	if fi, err := os.Stat(s.cfg.DBPath); err == nil {
		size = fi.Size()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": Version, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
		"core":      s.coreStatus(),
		"auth_mode": s.cfg.AuthMode, "data_dir": s.cfg.DataDir, "db_path": s.cfg.DBPath, "db_bytes": size,
		"uptime": time.Since(s.started).Round(time.Second).String(), "timezone": time.Now().Location().String(),
		"counts": s.store.CountsFor(r.Context(), actorID(r.Context())),
	})
}

// handleBackup downloads the whole database, an admin-only box operation.
func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	dir := filepath.Join(s.cfg.DataDir, "backups")
	name := fmt.Sprintf("pocket-sign-%s.db", time.Now().Format("20060102-150405"))
	dst := filepath.Join(dir, name)
	if err := s.store.Backup(r.Context(), dst); err != nil {
		s.fail(w, err, "backup")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.sqlite3")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeFile(w, r, dst)
}
