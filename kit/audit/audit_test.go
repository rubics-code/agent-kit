package audit

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestRecordsToTheTableAndToTheLog(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	l, err := New(db, slog.New(slog.NewTextHandler(&buf, nil)), func() time.Time { return time.Unix(100, 0) })
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Record(t.Context(), Entry{UserID: "staff:sam", Tool: "stock_move", Outcome: Denied, Detail: "no scope"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Record(t.Context(), Entry{UserID: "staff:alex", Tool: "stock_move", Outcome: Done}); err != nil {
		t.Fatal(err)
	}
	got, err := l.List(t.Context(), Query{UserID: "staff:sam"})
	if err != nil || len(got) != 1 || got[0].Outcome != Denied || !got[0].Time.Equal(time.Unix(100, 0)) {
		t.Fatal(got, err)
	}
	if !strings.Contains(buf.String(), "kit.audit.tool_call") || !strings.Contains(buf.String(), "level=WARN") {
		t.Fatal(buf.String())
	}
}
