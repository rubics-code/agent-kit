// Package threads keeps the list of each person's conversations on the
// server: the title, the pin and when it last changed. The history itself is
// the agent's session. So a person sees the same threads on each device.
package threads

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

// Kinds of conversation. A channel (shared) comes in a later step.
const Chat = "chat"

// ErrNotFound is the error for a thread that is not the person's.
var ErrNotFound = errors.New("there is no such thread")

type row struct {
	UserID    string `gorm:"primaryKey"`
	ID        string `gorm:"primaryKey"`
	App       string
	Kind      string
	Title     string
	Pinned    bool
	CreatedAt time.Time `gorm:"autoCreateTime:false"`
	UpdatedAt time.Time `gorm:"index;autoUpdateTime:false"`
}

func (row) TableName() string { return "kit_threads" }

// Thread is one conversation as the console lists it.
type Thread struct {
	ID        string    `json:"id"`
	UserID    string    `json:"-"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Pinned    bool      `json:"pinned"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (r row) thread() Thread {
	return Thread{ID: r.ID, UserID: r.UserID, Kind: r.Kind, Title: r.Title, Pinned: r.Pinned, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// Store keeps the threads in SQL.
type Store struct {
	db  *gorm.DB
	now func() time.Time
}

func New(db *gorm.DB) (*Store, error) {
	if err := db.AutoMigrate(&row{}); err != nil {
		return nil, err
	}
	return &Store{db: db, now: func() time.Time { return time.Now().UTC() }}, nil
}

// TitleFrom makes a title from a person's first message.
func TitleFrom(text string) string {
	t := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(t) <= 60 {
		return t
	}
	r := []rune(t)
	return strings.TrimSpace(string(r[:59])) + "…"
}

// Touch records a message in a thread. A new thread gets its title from the
// first text.
func (s *Store) Touch(ctx context.Context, app, user, id, text string) error {
	now := s.now()
	var cur row
	err := s.db.WithContext(ctx).Where("user_id = ? AND id = ?", user, id).First(&cur).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		title := TitleFrom(text)
		if title == "" {
			title = "New thread"
		}
		return s.db.WithContext(ctx).Create(&row{UserID: user, ID: id, App: app, Kind: Chat, Title: title, CreatedAt: now, UpdatedAt: now}).Error
	case err != nil:
		return err
	}
	return s.db.WithContext(ctx).Model(&row{}).Where("user_id = ? AND id = ?", user, id).Update("updated_at", now).Error
}

// List gives a person's threads, pinned first, then the newest. With user
// "", it gives every thread (a laptop, where each session has its own user).
func (s *Store) List(ctx context.Context, user string) ([]Thread, error) {
	q := s.db.WithContext(ctx).Order("pinned DESC").Order("updated_at DESC").Limit(500)
	if user != "" {
		q = q.Where("user_id = ?", user)
	}
	var rows []row
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Thread, len(rows))
	for i, r := range rows {
		out[i] = r.thread()
	}
	return out, nil
}

// Get gives one thread of a person. With user "", any user's thread.
func (s *Store) Get(ctx context.Context, user, id string) (Thread, error) {
	q := s.db.WithContext(ctx).Where("id = ?", id)
	if user != "" {
		q = q.Where("user_id = ?", user)
	}
	var r row
	err := q.First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Thread{}, ErrNotFound
	}
	return r.thread(), err
}

// Change is a rename or a pin. A nil field stays as it is.
type Change struct {
	Title  *string `json:"title,omitempty"`
	Pinned *bool   `json:"pinned,omitempty"`
}

// Update changes a person's thread.
func (s *Store) Update(ctx context.Context, user, id string, c Change) (Thread, error) {
	t, err := s.Get(ctx, user, id)
	if err != nil {
		return Thread{}, err
	}
	set := map[string]any{}
	if c.Title != nil {
		title := TitleFrom(*c.Title)
		if title == "" {
			return Thread{}, errors.New("a title cannot be empty")
		}
		set["title"] = title
	}
	if c.Pinned != nil {
		set["pinned"] = *c.Pinned
	}
	if len(set) > 0 {
		if err := s.db.WithContext(ctx).Model(&row{}).Where("user_id = ? AND id = ?", t.UserID, id).Updates(set).Error; err != nil {
			return Thread{}, err
		}
	}
	return s.Get(ctx, t.UserID, id)
}
