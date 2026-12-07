// Package users keeps the people who may use an agent, each with one role,
// and decides which tools a role may use. Cloudflare Access proves who a
// person is (package access); this package decides what that person may do.
package users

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

// User is one person, or one Access service token, with one role.
type User struct {
	// Email is the person's email in lower case, or a service token's
	// common name.
	Email string `gorm:"primaryKey"`
	Role  string
	// Name is the person's display name, for example "Matt". It is "" when
	// the admin has not given one.
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (User) TableName() string { return "kit_users" }

// ErrUnknownRole is returned for a role that is not in the agent's list.
var ErrUnknownRole = errors.New("the role is not one of the agent's roles")

// ErrLastAdmin is returned for a change that would leave no admin.
var ErrLastAdmin = errors.New("the agent must keep at least one admin")

// Store keeps the users in the agent's database.
type Store struct {
	db    *gorm.DB
	rules Rules
	now   func() time.Time
}

// New migrates the table and gives a Store.
func New(db *gorm.DB, rules Rules) (*Store, error) {
	if err := rules.Check(); err != nil {
		return nil, err
	}
	if err := db.AutoMigrate(&User{}); err != nil {
		return nil, err
	}
	return &Store{db: db, rules: rules, now: func() time.Time { return time.Now().UTC() }}, nil
}

// Rules gives the store's rules.
func (s *Store) Rules() Rules { return s.rules }

// Normalize gives the stored form of an email: trimmed, in lower case.
func Normalize(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func checkEmail(email string) error {
	if email == "" || len(email) > 254 || strings.ContainsAny(email, " \t\r\n<>\"") {
		return fmt.Errorf("%q is not an email or a service token name", email)
	}
	return nil
}

// Get gives a user. ok is false when the user is not in the list.
func (s *Store) Get(ctx context.Context, email string) (User, bool, error) {
	var u User
	err := s.db.WithContext(ctx).Where(map[string]any{"email": Normalize(email)}).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return User{}, false, nil
	}
	return u, err == nil, err
}

// List gives all users, sorted by email.
func (s *Store) List(ctx context.Context) ([]User, error) {
	out := []User{}
	err := s.db.WithContext(ctx).Order("email").Find(&out).Error
	return out, err
}

// Put adds a user or changes a user's role.
func (s *Store) Put(ctx context.Context, email, role string) (User, error) {
	email = Normalize(email)
	if err := checkEmail(email); err != nil {
		return User{}, err
	}
	if !slices.Contains(s.rules.Roles, role) {
		return User{}, fmt.Errorf("%w: %q (the roles are %s)", ErrUnknownRole, role, strings.Join(s.rules.Roles, ", "))
	}
	var out User
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cur User
		err := tx.Where(map[string]any{"email": email}).First(&cur).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			out = User{Email: email, Role: role, CreatedAt: s.now(), UpdatedAt: s.now()}
			return tx.Create(&out).Error
		case err != nil:
			return err
		}
		if cur.Role == s.rules.Admin() && role != cur.Role {
			if err := s.keepAnAdmin(tx); err != nil {
				return err
			}
		}
		cur.Role, cur.UpdatedAt = role, s.now()
		out = cur
		return tx.Model(&User{}).Where(map[string]any{"email": email}).Updates(map[string]any{"role": role, "updated_at": cur.UpdatedAt}).Error
	})
	return out, err
}

// Remove deletes a user. It refuses to remove the last admin.
func (s *Store) Remove(ctx context.Context, email string) error {
	email = Normalize(email)
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cur User
		if err := tx.Where(map[string]any{"email": email}).First(&cur).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%s is not a user", email)
			}
			return err
		}
		if cur.Role == s.rules.Admin() {
			if err := s.keepAnAdmin(tx); err != nil {
				return err
			}
		}
		return tx.Where(map[string]any{"email": email}).Delete(&User{}).Error
	})
}

// keepAnAdmin fails when there is one admin or none, before a change that
// takes the admin role from one user.
func (s *Store) keepAnAdmin(tx *gorm.DB) error {
	var n int64
	if err := tx.Model(&User{}).Where(map[string]any{"role": s.rules.Admin()}).Count(&n).Error; err != nil {
		return err
	}
	if n <= 1 {
		return ErrLastAdmin
	}
	return nil
}

// Bootstrap adds email as an admin when the agent has no admin. It is how the
// first admin gets in. It does nothing when an admin exists.
func (s *Store) Bootstrap(ctx context.Context, email string) (bool, error) {
	if strings.TrimSpace(email) == "" {
		return false, nil
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&User{}).Where(map[string]any{"role": s.rules.Admin()}).Count(&n).Error; err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	_, err := s.Put(ctx, email, s.rules.Admin())
	return err == nil, err
}

// MaxName is the most characters in a display name.
const MaxName = 60

// SetName gives a user a display name. An empty name removes it.
func (s *Store) SetName(ctx context.Context, email, name string) (User, error) {
	email = Normalize(email)
	name = strings.Join(strings.Fields(name), " ")
	if n := utf8.RuneCountInString(name); n > MaxName {
		return User{}, fmt.Errorf("a name has at most %d characters, not %d", MaxName, n)
	}
	u, ok, err := s.Get(ctx, email)
	if err != nil {
		return User{}, err
	}
	if !ok {
		return User{}, fmt.Errorf("%s is not a user", email)
	}
	u.Name, u.UpdatedAt = name, s.now()
	err = s.db.WithContext(ctx).Model(&User{}).Where(map[string]any{"email": email}).Updates(map[string]any{"name": name, "updated_at": u.UpdatedAt}).Error
	return u, err
}

// Label names a person for the agent: "Matt (matt@example.com, owner)", or
// the email and the role when the person has no name.
func Label(u User) string {
	if u.Name == "" {
		return fmt.Sprintf("%s (%s)", u.Email, u.Role)
	}
	return fmt.Sprintf("%s (%s, %s)", u.Name, u.Email, u.Role)
}
