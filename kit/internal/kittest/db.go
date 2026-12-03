package kittest

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// DSN is the database of one test. With KIT_TEST_POSTGRES (a postgres://
// URL) it is a new schema in that database, dropped at the end of the test,
// so the store tests also run on Postgres. Without it, it is a SQLite file.
// Open the same DSN again to test a restart.
func DSN(t *testing.T) string {
	t.Helper()
	base := os.Getenv("KIT_TEST_POSTGRES")
	if base == "" {
		return filepath.Join(t.TempDir(), "kit.db")
	}
	schema := "t_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	admin := Open(t, base)
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error })
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

// Open opens a DSN from DSN, and closes it at the end of the test.
func Open(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	d := sqlite.Open(dsn)
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		d = postgres.Open(dsn)
	}
	db, err := gorm.Open(d, &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	return db
}
