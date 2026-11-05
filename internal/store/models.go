package store

import "strings"

// User is an account on this box.
type User struct {
	ID           int64  `json:"id"`
	Email        string `json:"email"`
	Name         string `json:"name"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"` // admin | member
	CreatedAt    string `json:"created_at"`
}

// APIToken is a personal access token (hash stored, plaintext shown once).
type APIToken struct {
	ID         int64   `json:"id"`
	UserID     int64   `json:"user_id"`
	Name       string  `json:"name"`
	Prefix     string  `json:"prefix"`
	LastUsedAt *string `json:"last_used_at"`
	CreatedAt  string  `json:"created_at"`
}

// File is a PDF kept for a document: the original or the signed result.
// The bytes live on disk under DATA_DIR/files (content-addressed).
type File struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"-"`
	SHA256    string     `json:"sha256"`
	Name      string     `json:"name"`
	Size      int64      `json:"size"`
	Pages     []PageSize `json:"pages"`
	CreatedAt string     `json:"created_at"`
}

// PageSize is a page as shown (rotation applied), in PDF points.
type PageSize struct {
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Document is one PDF going round for signatures (Kind "document") or a
// reusable template (Kind "template"). See docs/design.md.
type Document struct {
	ID           int64  `json:"id"`
	UserID       int64  `json:"-"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	Message      string `json:"message"`
	FileID       int64  `json:"-"`
	SealedFileID *int64 `json:"-"`
	Status       string `json:"status"`
	OrderMode    string `json:"order_mode"`
	SelfSign     bool   `json:"self_sign"`
	Certificate  bool   `json:"certificate"`
	ExpiresAt    string `json:"expires_at"`
	RemindEvery  int    `json:"remind_every"`
	RemindMax    int    `json:"remind_max"`
	SentAt       string `json:"sent_at"`
	CompletedAt  string `json:"completed_at"`
	VoidReason   string `json:"void_reason"`
	TemplateID   *int64 `json:"template_id"`
	DirectNonce  string `json:"-"`
	DirectHash   string `json:"-"`
	Uses         int    `json:"uses"`
	Text         string `json:"-"`
	Summary      string `json:"-"` // JSON
	Filed        string `json:"-"` // JSON
	TaskID       *int64 `json:"-"`
	Source       string `json:"source"`
	SourceRef    string `json:"source_ref"`
	SourceURL    string `json:"source_url"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// Ended reports whether nothing can happen to the document any more.
func (d Document) Ended() bool {
	switch d.Status {
	case "completed", "declined", "voided", "expired":
		return true
	}
	return false
}

// Recipient is one person a document goes to. UserID is the OWNER's id.
type Recipient struct {
	ID            int64  `json:"id"`
	UserID        int64  `json:"-"`
	DocumentID    int64  `json:"document_id"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	Role          string `json:"role"` // signer | approver | viewer | cc
	RoleName      string `json:"role_name"`
	Position      int    `json:"position"`
	Status        string `json:"status"` // draft | waiting | sent | opened | done | declined
	Nonce         string `json:"-"`
	TokenHash     string `json:"-"`
	AccessCode    string `json:"-"` // bcrypt
	VerifyEmail   bool   `json:"verify_email"`
	EmailCode     string `json:"-"`
	EmailCodeAt   string `json:"-"`
	CodeFails     int    `json:"-"`
	LockedUntil   string `json:"-"`
	SentAt        string `json:"sent_at"`
	OpenedAt      string `json:"opened_at"`
	DoneAt        string `json:"done_at"`
	DeclinedAt    string `json:"declined_at"`
	DeclineReason string `json:"decline_reason"`
	IP            string `json:"ip"`
	UserAgent     string `json:"user_agent"`
	AuthMethod    string `json:"auth_method"`
	RemindedAt    string `json:"reminded_at"`
	Reminders     int    `json:"reminders"`
	EmailError    string `json:"email_error"`
	ContactID     *int64 `json:"contact_id"`
	TaskID        *int64 `json:"-"`
	CreatedAt     string `json:"created_at"`
}

// Acts reports whether the person has to do something for the document to
// be complete (cc only gets the copy).
func (r Recipient) Acts() bool { return r.Role != "cc" }

// Field is a box on a page; coordinates are fractions of the page as shown,
// origin top left.
type Field struct {
	ID          int64   `json:"id"`
	UserID      int64   `json:"-"`
	DocumentID  int64   `json:"-"`
	RecipientID int64   `json:"recipient_id"`
	Kind        string  `json:"kind"` // signature | initials | name | email | date | text | checkbox | company | title
	Page        int     `json:"page"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	W           float64 `json:"w"`
	H           float64 `json:"h"`
	Required    bool    `json:"required"`
	Label       string  `json:"label"`
	Value       string  `json:"value"`
	FilledAt    string  `json:"filled_at"`
	CreatedAt   string  `json:"-"`
}

// AuditEvent is one line of a document's history.
type AuditEvent struct {
	ID            int64  `json:"id"`
	UserID        int64  `json:"-"`
	DocumentID    int64  `json:"document_id"`
	DocumentTitle string `json:"document_title,omitempty"`
	RecipientID   *int64 `json:"recipient_id"`
	Action        string `json:"action"`
	Actor         string `json:"actor"`
	IP            string `json:"ip"`
	UserAgent     string `json:"user_agent"`
	Detail        string `json:"detail"`
	At            string `json:"at"`
}

// SavedSignature is a person's own signature or initials, kept for next time.
type SavedSignature struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"-"`
	Kind      string `json:"kind"`   // signature | initials
	Method    string `json:"method"` // draw | type | upload
	Data      string `json:"data"`   // data:image/png;base64,…
	TypedText string `json:"typed_text"`
	Font      string `json:"font"`
	IsDefault bool   `json:"is_default"`
	CreatedAt string `json:"created_at"`
}

// Settings are one person's settings plus the box-wide ones (title, setup
// flag, seal name). A Pocket app connection is "core" (an app link through
// Core), "direct" (URL + token) or "off"; "" = not chosen yet.
type Settings struct {
	Title         string `json:"title"`
	SetupComplete bool   `json:"setup_complete"`
	SealName      string `json:"seal_name"` // box: the name on the digital seal

	DateFormat string `json:"date_format"`
	TimeFormat string `json:"time_format"`
	WeekStart  int    `json:"week_start"` // 1 = Monday, 7 = Sunday

	// New documents start with these.
	DefaultExpiryDays  int    `json:"default_expiry_days"`  // 0 = never
	DefaultRemindEvery int    `json:"default_remind_every"` // days, 0 = no reminders
	DefaultOrder       string `json:"default_order"`        // parallel | sequential
	DefaultCertificate bool   `json:"default_certificate"`
	CopyMe             bool   `json:"copy_me"`     // email me the signed PDF too
	SenderName         string `json:"sender_name"` // '' = the account name

	// Email: through Pocket Mail (mail), an SMTP server (smtp) or not at all (none).
	EmailVia     string `json:"email_via"`
	MailFrom     string `json:"mail_from"` // which Pocket Mail account sends ('' = Mail's default)
	SMTPHost     string `json:"smtp_host"`
	SMTPPort     int    `json:"smtp_port"`
	SMTPUser     string `json:"smtp_user"`
	SMTPPassword string `json:"smtp_password"`
	SMTPFrom     string `json:"smtp_from"`
	SMTPFromName string `json:"smtp_from_name"`
	SMTPTLS      string `json:"smtp_tls"` // starttls | tls | none
	AttachSigned bool   `json:"attach_signed"`

	// Notifications (pushes through Apprise / ntfy / a JSON webhook).
	NotifyOpened    bool   `json:"notify_opened"`
	NotifySigned    bool   `json:"notify_signed"`
	NotifyCompleted bool   `json:"notify_completed"`
	NotifyDeclined  bool   `json:"notify_declined"`
	NotifyExpired   bool   `json:"notify_expired"`
	NotifyURL       string `json:"notify_url"`
	NotifyFormat    string `json:"notify_format"` // apprise | ntfy | json

	// Pocket Contacts: pick people.
	ContactsMode      string `json:"contacts_mode"`
	ContactsURL       string `json:"contacts_url"`
	ContactsToken     string `json:"contacts_token"`
	ContactsPublicURL string `json:"contacts_public_url"`

	// Pocket Mail: send the emails from your own mailbox.
	MailMode      string `json:"mail_mode"`
	MailURL       string `json:"mail_url"`
	MailToken     string `json:"mail_token"`
	MailPublicURL string `json:"mail_public_url"`

	// Pocket Documents: start from a PDF there, file the signed PDF there.
	DocumentsMode      string `json:"documents_mode"`
	DocumentsURL       string `json:"documents_url"`
	DocumentsToken     string `json:"documents_token"`
	DocumentsPublicURL string `json:"documents_public_url"`
	DocumentsAuto      bool   `json:"documents_auto"` // file every signed PDF
	DocumentsTags      string `json:"documents_tags"`

	// Pocket Files: start from a PDF there, save the signed PDF into a folder.
	FilesMode      string `json:"files_mode"`
	FilesURL       string `json:"files_url"`
	FilesToken     string `json:"files_token"`
	FilesPublicURL string `json:"files_public_url"`
	FilesAuto      bool   `json:"files_auto"`
	FilesFolder    string `json:"files_folder"`

	// Pocket Tasks: "Sign …" when something waits for you; a follow-up for what you sent.
	TasksMode      string `json:"tasks_mode"`
	TasksURL       string `json:"tasks_url"`
	TasksToken     string `json:"tasks_token"`
	TasksPublicURL string `json:"tasks_public_url"`
	TasksInbox     bool   `json:"tasks_inbox"`
	TasksFollowup  bool   `json:"tasks_followup"`

	// Pocket Invoicing: send an invoice PDF for signing.
	InvoicingMode      string `json:"invoicing_mode"`
	InvoicingURL       string `json:"invoicing_url"`
	InvoicingToken     string `json:"invoicing_token"`
	InvoicingPublicURL string `json:"invoicing_public_url"`

	// AI: summaries, explanations, placing boxes, invitation messages —
	// Pocket AI through Core, or an OpenAI-compatible API with the person's own key.
	AIProvider    string `json:"ai_provider"` // auto | pocket | openai
	AIPocketModel string `json:"ai_pocket_model"`
	OpenAIKey     string `json:"openai_api_key"`
	OpenAIModel   string `json:"openai_model"`
	OpenAIBaseURL string `json:"openai_base_url"`
}

// SplitTags turns "a, b ,c" into clean lowercase tags.
func SplitTags(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.Split(s, ",") {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// JoinTags is the stored form of tags.
func JoinTags(s string) string { return strings.Join(SplitTags(s), ", ") }
