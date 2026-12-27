package diagnostics

import (
	"easytier.desktop/internal/domain"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJournalRotatesBoundedAndRestores(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	j, _, e := OpenJournal(dir, 1024, 2)
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 80; i++ {
		if e = j.Append(domain.Log{Time: "2026-11-15T00:00:00Z", Level: "info", Message: fmt.Sprintf("event-%02d-%s", i, strings.Repeat("x", 90))}); e != nil {
			t.Fatal(e)
		}
	}
	_ = j.Close()
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) > 3 {
		t.Fatal(entries, e)
	}
	for _, entry := range entries {
		st, _ := entry.Info()
		if st.Size() > 1024 || st.Mode().Perm() != 0600 {
			t.Fatal("unbounded or unprotected log", st)
		}
	}
	j, tail, e := OpenJournal(dir, 1024, 2)
	if e != nil {
		t.Fatal(e)
	}
	defer j.Close()
	if len(tail) == 0 || !strings.Contains(tail[len(tail)-1].Message, "event-79") {
		t.Fatal("last record missing", tail)
	}
}
func TestJournalRejectsSymlinkAndSurfacesRotationFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	j, _, e := OpenJournal(dir, 1024, 1)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(dir, "events.1.jsonl"), 0700); e != nil {
		t.Fatal(e)
	}
	failed := false
	for i := 0; i < 20; i++ {
		e = j.Append(domain.Log{Message: strings.Repeat("x", 300)})
		if e != nil {
			failed = true
			break
		}
	}
	if !failed {
		t.Fatal("rotation failure hidden")
	}
	_ = j.Close()
	dir = filepath.Join(t.TempDir(), "logs")
	_ = os.Mkdir(dir, 0700)
	if e = os.Symlink(filepath.Join(t.TempDir(), "outside"), filepath.Join(dir, "events.jsonl")); e != nil {
		t.Skip(e)
	}
	if _, _, e = OpenJournal(dir, 1024, 1); e == nil {
		t.Fatal("log symlink accepted")
	}
}
