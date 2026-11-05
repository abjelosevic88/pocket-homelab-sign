// Package pocket talks to sibling Pocket apps: Pocket Contacts (who signs),
// Pocket Mail (sending the emails from the person's own mailbox), Pocket
// Documents and Pocket Files (where a PDF comes from and where the signed
// one goes), Pocket Tasks ("Sign …") and Pocket Invoicing (an invoice to
// sign). Same bearer-token JSON API everywhere.
package pocket

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client is a bearer-token JSON client for one Pocket app.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New creates a client.
func New(baseURL, token string, timeout time.Duration) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), Token: token, HTTP: &http.Client{Timeout: timeout}}
}

// Configured reports whether URL and token are set.
func (c *Client) Configured() bool { return c != nil && c.BaseURL != "" && c.Token != "" }

// ErrNotFound is a 404 from the sibling app.
var ErrNotFound = errors.New("not found")

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body any, v any) error {
	if !c.Configured() {
		return errors.New("not configured")
	}
	u := c.BaseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return errors.New("token rejected (401)")
	}
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		_ = json.Unmarshal(b, &e)
		if e.Error != "" {
			return fmt.Errorf("HTTP %d: %s", res.StatusCode, e.Error)
		}
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if v == nil || res.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(v)
}

// Health is the connection test for any Pocket app: /healthz plus a token check.
func (c *Client) Health(ctx context.Context) (string, error) {
	var out struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if !c.Configured() {
		return "", errors.New("not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/healthz", nil)
	if err != nil {
		return "", err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", res.StatusCode)
	}
	_ = json.NewDecoder(res.Body).Decode(&out)
	var me map[string]any
	if err := c.do(ctx, http.MethodGet, "/api/v1/auth/me", nil, nil, &me); err != nil {
		return out.Version, err
	}
	return out.Version, nil
}

// Do is a raw JSON call (for a connection test).
func (c *Client) Do(ctx context.Context, method, path string, q url.Values, body, v any) error {
	return c.do(ctx, method, path, q, body, v)
}

// list decodes a list that may be bare or wrapped in {key:[…]} / {results:[…]}.
func list[T any](raw json.RawMessage, keys ...string) ([]T, error) {
	var out []T
	if err := json.Unmarshal(raw, &out); err == nil {
		return out, nil
	}
	var wrap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return nil, err
	}
	for _, k := range append(keys, "results", "items") {
		if b, ok := wrap[k]; ok {
			if err := json.Unmarshal(b, &out); err != nil {
				return nil, err
			}
			return out, nil
		}
	}
	return []T{}, nil
}

// doRaw sends a raw body (nil = none) and returns the response bytes (up to max).
func (c *Client) doRaw(ctx context.Context, method, path string, q url.Values, body io.Reader, contentType string, max int64) ([]byte, string, error) {
	if !c.Configured() {
		return nil, "", errors.New("not configured")
	}
	u := c.BaseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return nil, "", errors.New("token rejected (401)")
	case res.StatusCode == http.StatusNotFound:
		return nil, "", ErrNotFound
	case res.StatusCode == http.StatusForbidden:
		var e struct {
			Error string `json:"error"`
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
		_ = json.Unmarshal(b, &e)
		return nil, "", &Forbidden{Msg: e.Error}
	case res.StatusCode >= 300:
		var e struct {
			Error string `json:"error"`
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4000))
		_ = json.Unmarshal(b, &e)
		return nil, "", &HTTPError{Status: res.StatusCode, Msg: e.Error, Body: b}
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(b)) > max {
		return nil, "", fmt.Errorf("the file is larger than %d MB", max>>20)
	}
	return b, res.Header.Get("Content-Type"), nil
}

// HTTPError is any other answer that is not a success.
type HTTPError struct {
	Status int
	Msg    string
	Body   []byte
}

func (e *HTTPError) Error() string {
	if e.Msg != "" {
		return fmt.Sprintf("HTTP %d: %s", e.Status, e.Msg)
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

// Forbidden is a 403: the app (or its link) does not allow this.
type Forbidden struct{ Msg string }

func (e *Forbidden) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return "not allowed (403)"
}

// ---------------- Pocket Contacts ----------------

// Contact is a card in Pocket Contacts.
type Contact struct {
	ID     int64    `json:"id"`
	FN     string   `json:"fn"`
	Org    string   `json:"org"`
	Title  string   `json:"title"`
	Emails []string `json:"emails"`
	Phones []string `json:"phones"`
}

// SearchContacts finds the person's contacts.
func (c *Client) SearchContacts(ctx context.Context, q string, limit int) ([]Contact, error) {
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/api/v1/search", url.Values{"q": {q}, "limit": {fmt.Sprint(limit)}}, nil, &raw); err != nil {
		return nil, err
	}
	out, err := list[Contact](raw, "contacts")
	if len(out) > limit {
		out = out[:limit]
	}
	return out, err
}

// ---------------- Pocket Mail ----------------

// MailAddress is a name and address as Pocket Mail takes them.
type MailAddress struct {
	Name string `json:"name"`
	Addr string `json:"addr"`
}

// MailAttachment is a file sent with an email (base64 data).
type MailAttachment struct {
	Filename string `json:"filename"`
	MIME     string `json:"mime"`
	Data     string `json:"data"`
}

// Mail is one email Pocket Mail sends from one of the person's accounts.
type Mail struct {
	From        string           `json:"from,omitempty"` // which account ("" = Mail's default)
	To          []MailAddress    `json:"to"`
	Subject     string           `json:"subject"`
	BodyHTML    string           `json:"body_html"`
	BodyText    string           `json:"body_text"`
	Attachments []MailAttachment `json:"attachments,omitempty"`
}

// SendMail hands an email to Pocket Mail (it lands in the Sent folder).
func (c *Client) SendMail(ctx context.Context, m Mail) error {
	var out struct {
		Status string `json:"status"`
	}
	return c.do(ctx, http.MethodPost, "/api/v1/send", nil, m, &out)
}

// ---------------- Pocket Documents ----------------

// Document is a document in Pocket Documents.
type Document struct {
	ID            int64  `json:"id"`
	Title         string `json:"title"`
	OriginalName  string `json:"original_name"`
	Created       string `json:"created"`
	AddedAt       string `json:"added_at"`
	Mime          string `json:"mime"`
	Correspondent string `json:"correspondent_name"`
}

// SearchDocuments finds the person's documents (newest first without a query).
func (c *Client) SearchDocuments(ctx context.Context, q string, limit int) ([]Document, error) {
	v := url.Values{"limit": {fmt.Sprint(limit)}, "no_facets": {"1"}}
	if q != "" {
		v.Set("q", q)
	}
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/api/v1/documents", v, nil, &raw); err != nil {
		return nil, err
	}
	return list[Document](raw, "documents")
}

// DownloadDocument reads a document's original file.
func (c *Client) DownloadDocument(ctx context.Context, id int64, max int64) ([]byte, string, error) {
	return c.doRaw(ctx, http.MethodGet, fmt.Sprintf("/api/v1/documents/%d/download", id), url.Values{"original": {"1"}}, nil, "", max)
}

// Tag is a tag in Pocket Documents.
type Tag struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// EnsureTags returns the ids of these tag names, adding the missing ones.
func (c *Client) EnsureTags(ctx context.Context, names []string) ([]int64, error) {
	if len(names) == 0 {
		return nil, nil
	}
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/api/v1/tags", url.Values{"page_size": {"1000"}}, nil, &raw); err != nil {
		return nil, err
	}
	have, err := list[Tag](raw, "tags")
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, n := range names {
		found := false
		for _, t := range have {
			if strings.EqualFold(t.Name, n) {
				ids, found = append(ids, t.ID), true
				break
			}
		}
		if found {
			continue
		}
		var t Tag
		if err := c.do(ctx, http.MethodPost, "/api/v1/tags", nil, map[string]any{"name": n}, &t); err != nil {
			return ids, err
		}
		if t.ID > 0 {
			ids = append(ids, t.ID)
		}
	}
	return ids, nil
}

// UploadDocument files a PDF in Pocket Documents. A file it already has
// (same bytes) is not added twice: the existing id comes back.
func (c *Client) UploadDocument(ctx context.Context, name, title, created, externalID string, tags []int64, data []byte) (int64, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("title", title)
	if created != "" {
		_ = mw.WriteField("created", created)
	}
	_ = mw.WriteField("source", "sign")
	if externalID != "" {
		_ = mw.WriteField("external_id", externalID)
	}
	if len(tags) > 0 {
		parts := make([]string, len(tags))
		for i, t := range tags {
			parts[i] = fmt.Sprint(t)
		}
		_ = mw.WriteField("tags", strings.Join(parts, ","))
	}
	fw, err := mw.CreateFormFile("document", name)
	if err != nil {
		return 0, err
	}
	_, _ = fw.Write(data)
	_ = mw.Close()
	b, _, err := c.doRaw(ctx, http.MethodPost, "/api/v1/documents", nil, &buf, mw.FormDataContentType(), 1<<20)
	if err != nil {
		var he *HTTPError
		var dup struct {
			DuplicateOf int64 `json:"duplicate_of"`
		}
		if errors.As(err, &he) && he.Status == http.StatusConflict && json.Unmarshal(he.Body, &dup) == nil && dup.DuplicateOf > 0 {
			return dup.DuplicateOf, nil
		}
		return 0, err
	}
	var d struct {
		ID          int64 `json:"id"`
		DuplicateOf int64 `json:"duplicate_of"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return 0, err
	}
	return firstID(d.ID, d.DuplicateOf), nil
}

func firstID(v ...int64) int64 {
	for _, x := range v {
		if x > 0 {
			return x
		}
	}
	return 0
}

// ---------------- Pocket Files ----------------

// FileEntry is a file or folder in Pocket Files.
type FileEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	IsDir    bool   `json:"is_dir"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
	Mime     string `json:"mime"`
}

// ListFiles lists a folder ("/" = the top) of a space ("" = the person's own files).
func (c *Client) ListFiles(ctx context.Context, space, path string) ([]FileEntry, error) {
	var out struct {
		Entries []FileEntry `json:"entries"`
	}
	v := url.Values{"path": {path}}
	if space != "" {
		v.Set("space", space)
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/fs/list", v, nil, &out); err != nil {
		return nil, err
	}
	return out.Entries, nil
}

// DownloadFile reads one file.
func (c *Client) DownloadFile(ctx context.Context, space, path string, max int64) ([]byte, string, error) {
	v := url.Values{"path": {path}}
	if space != "" {
		v.Set("space", space)
	}
	return c.doRaw(ctx, http.MethodGet, "/api/v1/fs/raw", v, nil, "", max)
}

// UploadFile saves data as dir/name ("Signed/x.pdf" makes the folder); a
// file with that name already there keeps its place and this one gets a
// free name. Returns where it landed.
func (c *Client) UploadFile(ctx context.Context, space, dir, name string, data []byte) (*FileEntry, error) {
	v := url.Values{"path": {dir}, "name": {name}}
	if space != "" {
		v.Set("space", space)
	}
	b, _, err := c.doRaw(ctx, http.MethodPut, "/api/v1/fs/upload", v, bytes.NewReader(data), "application/pdf", 1<<20)
	if err != nil {
		return nil, err
	}
	var e FileEntry
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

// ---------------- Pocket Invoicing ----------------

// Invoice is an invoice in Pocket Invoicing.
type Invoice struct {
	ID         int64   `json:"id"`
	Number     string  `json:"number"`
	ClientName string  `json:"client_name"`
	Status     string  `json:"status"`
	IssueDate  string  `json:"issue_date"`
	Currency   string  `json:"currency"`
	Total      float64 `json:"total"`
}

// Invoices lists invoices (q matches number or client).
func (c *Client) Invoices(ctx context.Context, q string, limit int) ([]Invoice, error) {
	v := url.Values{"limit": {fmt.Sprint(limit)}}
	if q != "" {
		v.Set("q", q)
	}
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/api/v1/invoices", v, nil, &raw); err != nil {
		return nil, err
	}
	return list[Invoice](raw, "items")
}

// InvoicePDF reads an invoice as PDF.
func (c *Client) InvoicePDF(ctx context.Context, id int64, max int64) ([]byte, error) {
	b, _, err := c.doRaw(ctx, http.MethodGet, fmt.Sprintf("/api/v1/invoices/%d/pdf", id), nil, nil, "", max)
	return b, err
}

// ---------------- Pocket Tasks ----------------

// Task is a task in Pocket Tasks.
type Task struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

// CreateTask adds a task with a link back to Sign; due is YYYY-MM-DD or "".
func (c *Client) CreateTask(ctx context.Context, title, notes, due, link string) (*Task, error) {
	body := map[string]any{"title": title, "notes": notes, "url": link}
	if due != "" {
		body["due"] = due
	}
	var out Task
	if err := c.do(ctx, http.MethodPost, "/api/v1/tasks", nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CompleteTask ticks a task; a task that is gone counts as done.
func (c *Client) CompleteTask(ctx context.Context, id int64) error {
	err := c.do(ctx, http.MethodPost, fmt.Sprintf("/api/v1/tasks/%d/complete", id), nil, map[string]any{"done": true}, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}
