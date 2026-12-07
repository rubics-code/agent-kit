// Package threads keeps the list of each person's conversations on the
// server: the title, the pin and when it last changed. The history itself is
// the agent's session. So a person sees the same threads on each device.
package threads

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

// Kinds of conversation.
const (
	Chat    = "chat"    // one person's conversation with the agent
	Channel = "channel" // a team's shared conversation, with members
)

// ChannelUser is the session owner of a channel: no person owns it.
func ChannelUser(id string) string { return "channel:" + id }

type member struct {
	ChannelID string `gorm:"primaryKey"`
	Email     string `gorm:"primaryKey"`
	AddedBy   string
	AddedAt   time.Time `gorm:"autoCreateTime:false"`
}

func (member) TableName() string { return "kit_channel_members" }

// ErrNotFound is the error for a thread that is not the person's.
var ErrNotFound = errors.New("there is no such thread")

type row struct {
	UserID    string `gorm:"primaryKey"`
	ID        string `gorm:"primaryKey"`
	App       string
	Kind      string
	Title     string
	Purpose   string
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
	Purpose   string    `json:"purpose,omitempty"` // a channel: what the team uses it for
	Pinned    bool      `json:"pinned"`
	Members   []string  `json:"members,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (r row) thread() Thread {
	return Thread{ID: r.ID, UserID: r.UserID, Kind: r.Kind, Title: r.Title, Purpose: r.Purpose, Pinned: r.Pinned, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// Store keeps the threads in SQL.
type Store struct {
	db  *gorm.DB
	now func() time.Time
}

func New(db *gorm.DB) (*Store, error) {
	if err := db.AutoMigrate(&row{}, &member{}); err != nil {
		return nil, err
	}
	return &Store{db: db, now: func() time.Time { return time.Now().UTC() }}, nil
}

// MaxPurpose is the most characters in a channel's purpose. The purpose goes
// in each prompt of the channel, so it stays short.
const MaxPurpose = 500

// PurposeFrom cleans a channel's purpose: one paragraph, at most MaxPurpose
// characters.
func PurposeFrom(text string) (string, error) {
	p := strings.Join(strings.Fields(text), " ")
	if n := utf8.RuneCountInString(p); n > MaxPurpose {
		return "", fmt.Errorf("a purpose has at most %d characters, not %d", MaxPurpose, n)
	}
	return p, nil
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

// List gives a person's chats and the channels that they are a member of,
// pinned first, then the newest. With user "", it gives every thread (a
// laptop, where each session has its own user).
func (s *Store) List(ctx context.Context, user string) ([]Thread, error) {
	q := s.db.WithContext(ctx).Order("pinned DESC").Order("updated_at DESC").Limit(500)
	if user != "" {
		var ids []string
		if err := s.db.WithContext(ctx).Model(&member{}).Where("email = ?", user).Pluck("channel_id", &ids).Error; err != nil {
			return nil, err
		}
		owners := []string{user}
		for _, id := range ids {
			owners = append(owners, ChannelUser(id))
		}
		q = q.Where("user_id IN ?", owners)
	}
	var rows []row
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Thread, len(rows))
	for i, r := range rows {
		out[i] = r.thread()
		if r.Kind == Channel {
			out[i].Members, _ = s.Members(ctx, r.ID)
		}
	}
	return out, nil
}

// Get gives one thread that a person may see: their own chat, or a channel
// that they are a member of. With user "", any thread.
func (s *Store) Get(ctx context.Context, user, id string) (Thread, error) {
	var r row
	err := s.db.WithContext(ctx).Where("id = ? AND (user_id = ? OR user_id = ?)", id, user, ChannelUser(id)).First(&r).Error
	if user == "" {
		err = s.db.WithContext(ctx).Where("id = ?", id).First(&r).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Thread{}, ErrNotFound
	}
	if err != nil {
		return Thread{}, err
	}
	t := r.thread()
	if r.Kind == Channel {
		if t.Members, err = s.Members(ctx, id); err != nil {
			return Thread{}, err
		}
		if user != "" && !slices.Contains(t.Members, user) {
			return Thread{}, ErrNotFound
		}
	}
	return t, nil
}

// CreateChannel makes a channel with its first members. The person who
// makes it is a member.
func (s *Store) CreateChannel(ctx context.Context, app, id, title, purpose, by string, members []string) (Thread, error) {
	title = TitleFrom(title)
	if title == "" {
		return Thread{}, errors.New("a channel needs a name")
	}
	purpose, err := PurposeFrom(purpose)
	if err != nil {
		return Thread{}, err
	}
	now := s.now()
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row{UserID: ChannelUser(id), ID: id, App: app, Kind: Channel, Title: title, Purpose: purpose, CreatedAt: now, UpdatedAt: now}).Error; err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, m := range append([]string{by}, members...) {
			m = strings.ToLower(strings.TrimSpace(m))
			if m == "" || seen[m] {
				continue
			}
			seen[m] = true
			if err := tx.Create(&member{ChannelID: id, Email: m, AddedBy: by, AddedAt: now}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Thread{}, err
	}
	return s.Get(ctx, "", id)
}

// Members gives the emails of a channel's members.
func (s *Store) Members(ctx context.Context, id string) ([]string, error) {
	out := []string{}
	err := s.db.WithContext(ctx).Model(&member{}).Where("channel_id = ?", id).Order("email").Pluck("email", &out).Error
	return out, err
}

// AddMember adds a person to a channel. Adding a member twice changes nothing.
func (s *Store) AddMember(ctx context.Context, id, email, by string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return errors.New("give an email")
	}
	m := member{ChannelID: id, Email: email, AddedBy: by, AddedAt: s.now()}
	return s.db.WithContext(ctx).Where(member{ChannelID: id, Email: email}).FirstOrCreate(&m).Error
}

// RemoveMember takes a person out of a channel. The last member stays.
func (s *Store) RemoveMember(ctx context.Context, id, email string) error {
	ms, err := s.Members(ctx, id)
	if err != nil {
		return err
	}
	if len(ms) <= 1 {
		return errors.New("a channel keeps at least one member")
	}
	return s.db.WithContext(ctx).Where("channel_id = ? AND email = ?", id, strings.ToLower(strings.TrimSpace(email))).Delete(&member{}).Error
}

// Change is a rename, a pin, or a channel's new purpose. A nil field stays
// as it is.
type Change struct {
	Title   *string `json:"title,omitempty"`
	Pinned  *bool   `json:"pinned,omitempty"`
	Purpose *string `json:"purpose,omitempty"`
}

// Update changes a thread that the person may see. A channel's name and pin
// are the same for each member.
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
	if c.Purpose != nil {
		if t.Kind != Channel {
			return Thread{}, errors.New("only a channel has a purpose")
		}
		p, err := PurposeFrom(*c.Purpose)
		if err != nil {
			return Thread{}, err
		}
		set["purpose"] = p
	}
	if len(set) > 0 {
		if err := s.db.WithContext(ctx).Model(&row{}).Where("user_id = ? AND id = ?", t.UserID, id).Updates(set).Error; err != nil {
			return Thread{}, err
		}
	}
	// Read it again as the person: a channel's own user is not a member.
	return s.Get(ctx, user, id)
}

// About tells the agent which channel a turn is in: its name, its purpose and
// its members. It is "" for a chat. It goes in the turn's context, not in
// the session, so a new purpose counts from the next turn. label names a
// member, for example with the name and the role; nil gives the email.
func (s *Store) About(ctx context.Context, user, session string, label func(email string) string) string {
	id, ok := strings.CutPrefix(user, ChannelUser(""))
	if !ok || id != session {
		return ""
	}
	t, err := s.Get(ctx, "", id)
	if err != nil || t.Kind != Channel {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "This turn is in the team channel #%s.", t.Title)
	if t.Purpose != "" {
		fmt.Fprintf(&b, " The purpose of the channel: %s", t.Purpose)
		if !strings.HasSuffix(t.Purpose, ".") {
			b.WriteString(".")
		}
		b.WriteString(" Help with this purpose. Use its steps without more explanation.")
	}
	if len(t.Members) > 0 {
		names := make([]string, len(t.Members))
		for i, m := range t.Members {
			names[i] = m
			if label != nil {
				names[i] = label(m)
			}
		}
		fmt.Fprintf(&b, " Its members: %s. Call a member by their name when it is given.", strings.Join(names, ", "))
	}
	return b.String()
}
