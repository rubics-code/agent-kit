// Package audit keeps a record of each tool call: who asked, which tool, the
// hash of the arguments, who approved it, and the result. The record is only
// added to. The package has no update and no delete, and an agent has no
// switch to turn it off.
//
// Each entry also goes to slog, so it reaches OTLP when telemetry is on.
package audit

import (
	"context"
	"log/slog"
	"time"

	"gorm.io/gorm"
)

// Outcome is what happened to a tool call.
type Outcome string

const (
	// Denied: the caller does not hold the tool's scopes. The tool did not run.
	Denied Outcome = "denied"
	// ApprovalRequested: the tool asks a person to approve it.
	ApprovalRequested Outcome = "approval_requested"
	// Rejected: the person said no.
	Rejected Outcome = "rejected"
	// Done: the tool ran.
	Done Outcome = "done"
	// Failed: the tool ran and gave an error.
	Failed Outcome = "failed"
)

// Entry is one row.
type Entry struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	Time       time.Time `gorm:"index" json:"time"`
	Agent      string    `json:"agent"`
	UserID     string    `gorm:"index" json:"userId"`
	UserKind   string    `json:"userKind"`
	Source     string    `json:"source"`
	SessionID  string    `gorm:"index" json:"sessionId"`
	Invocation string    `json:"invocation"`
	CallID     string    `json:"callId"`
	Tool       string    `gorm:"index" json:"tool"`
	ArgsHash   string    `json:"argsHash"`
	Outcome    Outcome   `gorm:"index" json:"outcome"`
	// Approver is the user who answered the approval, when there was one.
	Approver string `json:"approver,omitempty"`
	// Detail is a short reason, for example the missing scopes. It never
	// holds the arguments or a secret.
	Detail string `json:"detail,omitempty"`
}

func (Entry) TableName() string { return "kit_audit" }

// Log writes entries to the database and to slog.
type Log struct {
	db  *gorm.DB
	log *slog.Logger
	now func() time.Time
}

// New migrates the table and gives a Log. A nil logger means slog.Default.
func New(db *gorm.DB, logger *slog.Logger, now func() time.Time) (*Log, error) {
	if err := db.AutoMigrate(&Entry{}); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Log{db: db, log: logger, now: now}, nil
}

// Record adds one entry. A database error goes to slog with the entry, so
// the entry is not lost, and Record returns it.
func (l *Log) Record(ctx context.Context, e Entry) error {
	e.ID = 0
	e.Time = l.now().UTC()
	err := l.db.WithContext(context.WithoutCancel(ctx)).Create(&e).Error
	level := slog.LevelInfo
	if err != nil || e.Outcome == Denied {
		level = slog.LevelWarn
	}
	attrs := []any{
		"agent", e.Agent, "user", e.UserID, "user_kind", e.UserKind, "source", e.Source,
		"session", e.SessionID, "tool", e.Tool, "args_hash", e.ArgsHash, "outcome", string(e.Outcome),
	}
	if e.Approver != "" {
		attrs = append(attrs, "approver", e.Approver)
	}
	if e.Detail != "" {
		attrs = append(attrs, "detail", e.Detail)
	}
	if err != nil {
		attrs = append(attrs, "store_error", err.Error())
	}
	l.log.Log(ctx, level, "kit.audit.tool_call", attrs...)
	return err
}

// Query is a filter for List.
type Query struct {
	UserID, SessionID, Tool string
	Limit                   int
}

// List gives entries, the newest first.
func (l *Log) List(ctx context.Context, q Query) ([]Entry, error) {
	tx := l.db.WithContext(ctx).Order("id DESC")
	if q.UserID != "" {
		tx = tx.Where("user_id = ?", q.UserID)
	}
	if q.SessionID != "" {
		tx = tx.Where("session_id = ?", q.SessionID)
	}
	if q.Tool != "" {
		tx = tx.Where("tool = ?", q.Tool)
	}
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 100
	}
	out := []Entry{}
	return out, tx.Limit(q.Limit).Find(&out).Error
}
