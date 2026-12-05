// Package inbox keeps each request that waits for approval, so that a person
// can approve it later, from any device, also when another person asked.
//
// A runner plugin records a request when a gated tool asks for approval, and
// records the decision and the tool's result. The Kit's run package checks
// who may decide, and sends a decision into the session of the person who
// asked.
package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
)

// The states of a request.
const (
	Pending  = "pending"
	Approved = "approved"
	Rejected = "rejected"
	Expired  = "expired"
)

// ErrDecided is the error for a decision on a request that is not pending.
var ErrDecided = errors.New("the request was decided already")

// ErrNotFound is the error for an unknown request.
var ErrNotFound = errors.New("there is no such request")

type row struct {
	ID          string `gorm:"primaryKey"` // the confirmation call ID
	CallID      string `gorm:"index"`      // the gated tool call's ID
	App         string
	UserID      string `gorm:"index"` // the person who asked
	SessionUser string // the session's owner, when it is not the person (a channel)
	SessionID   string
	Tool        string
	Title       string
	Summary     string
	ArgsHash    string
	Args        []byte
	State       string    `gorm:"index"`
	CreatedAt   time.Time `gorm:"autoCreateTime:false"`
	DecidedAt   *time.Time
	DecidedBy   string
	Reason      string
	Result      string
}

func (row) TableName() string { return "kit_approvals" }

// Request is one request for approval.
type Request struct {
	ID          string         `json:"id"`
	CallID      string         `json:"-"`
	App         string         `json:"-"`
	SessionID   string         `json:"threadId"`
	SessionUser string         `json:"-"`
	AskedBy     string         `json:"askedBy"`
	Tool        string         `json:"tool"`
	Title       string         `json:"title,omitempty"`
	Summary     string         `json:"summary"`
	ArgsHash    string         `json:"argsHash"`
	Args        map[string]any `json:"args,omitempty"`
	State       string         `json:"state"`
	CreatedAt   time.Time      `json:"createdAt"`
	DecidedAt   *time.Time     `json:"decidedAt,omitempty"`
	DecidedBy   string         `json:"decidedBy,omitempty"`
	Reason      string         `json:"reason,omitempty"`
	Result      string         `json:"result,omitempty"`
}

// RunUser is the session's owner, for a run in the session of the request.
func (q Request) RunUser() string {
	if q.SessionUser != "" {
		return q.SessionUser
	}
	return q.AskedBy
}

// Store keeps the requests in SQL.
type Store struct {
	db  *gorm.DB
	now func() time.Time
}

// New makes the table when it is not there.
func New(db *gorm.DB) (*Store, error) {
	if err := db.AutoMigrate(&row{}); err != nil {
		return nil, err
	}
	return &Store{db: db, now: func() time.Time { return time.Now().UTC() }}, nil
}

// SetClock replaces the clock, for a test.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func toRequest(r row) Request {
	q := Request{ID: r.ID, CallID: r.CallID, App: r.App, SessionID: r.SessionID, SessionUser: r.SessionUser, AskedBy: r.UserID, Tool: r.Tool, Title: r.Title,
		Summary: r.Summary, ArgsHash: r.ArgsHash, State: r.State, CreatedAt: r.CreatedAt, DecidedAt: r.DecidedAt,
		DecidedBy: r.DecidedBy, Reason: r.Reason, Result: r.Result}
	_ = json.Unmarshal(r.Args, &q.Args)
	return q
}

// Add records a new pending request. A second Add of the same ID changes
// nothing.
func (s *Store) Add(ctx context.Context, q Request) error {
	b, err := json.Marshal(q.Args)
	if err != nil {
		return err
	}
	r := row{ID: q.ID, CallID: q.CallID, App: q.App, UserID: q.AskedBy, SessionUser: q.SessionUser, SessionID: q.SessionID, Tool: q.Tool, Title: q.Title,
		Summary: q.Summary, ArgsHash: q.ArgsHash, Args: b, State: Pending, CreatedAt: s.now()}
	return s.db.WithContext(ctx).Where(row{ID: q.ID}).FirstOrCreate(&r).Error
}

// Get gives one request.
func (s *Store) Get(ctx context.Context, id string) (Request, error) {
	var r row
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, err
	}
	return toRequest(r), nil
}

// Decide records a decision on a pending request.
func (s *Store) Decide(ctx context.Context, id, state, by, reason string) error {
	now := s.now()
	res := s.db.WithContext(ctx).Model(&row{}).Where("id = ? AND state = ?", id, Pending).
		Updates(map[string]any{"state": state, "decided_at": now, "decided_by": by, "reason": reason})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := s.Get(ctx, id); err != nil {
			return err
		}
		return ErrDecided
	}
	return nil
}

// SetResult keeps the tool's answer for a decided request, by the gated
// call's ID.
func (s *Store) SetResult(ctx context.Context, callID, result string) error {
	return s.db.WithContext(ctx).Model(&row{}).Where("call_id = ? AND state <> ?", callID, Pending).Update("result", result).Error
}

// List gives the pending requests, then the requests decided after since,
// newest first.
func (s *Store) List(ctx context.Context, since time.Time) ([]Request, error) {
	var rows []row
	err := s.db.WithContext(ctx).Where("state = ? OR decided_at >= ?", Pending, since.UTC()).Order("created_at DESC").Limit(200).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Request, len(rows))
	for i, r := range rows {
		out[i] = toRequest(r)
	}
	return out, nil
}

// Older gives the pending requests made before t.
func (s *Store) Older(ctx context.Context, t time.Time) ([]Request, error) {
	var rows []row
	if err := s.db.WithContext(ctx).Where("state = ? AND created_at < ?", Pending, t.UTC()).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Request, len(rows))
	for i, r := range rows {
		out[i] = toRequest(r)
	}
	return out, nil
}

type deciderKey struct{}

type speakerKey struct{}

// WithSpeaker marks a run in a shared session (a channel) with the person
// who wrote the message. The roles, the tool guard and the requests use the
// speaker, not the session's owner. A2A cannot set it.
func WithSpeaker(ctx context.Context, email string) context.Context {
	return context.WithValue(ctx, speakerKey{}, email)
}

// Speaker gives the person who speaks in a run: the speaker of a shared
// session, else the session's own user.
func Speaker(ctx context.Context, sessionUser string) string {
	if e, ok := ctx.Value(speakerKey{}).(string); ok && e != "" {
		return e
	}
	return sessionUser
}

// WithDecider marks a run that the Kit starts for a decision in the inbox,
// with the person who decided. A2A cannot set it.
func WithDecider(ctx context.Context, email string) context.Context {
	return context.WithValue(ctx, deciderKey{}, email)
}

// DeciderFrom gives the person who decided, when the Kit started the run.
func DeciderFrom(ctx context.Context) (string, bool) {
	e, ok := ctx.Value(deciderKey{}).(string)
	return e, ok && e != ""
}
