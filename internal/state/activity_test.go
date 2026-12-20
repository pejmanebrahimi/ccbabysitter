package state

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// Activity starts where it left off: a new Log on the same folder shows the
// entries written before, up to the newest 500, and the debugging lines
// Activity never shows are not kept.
func TestActivityIsKeptAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	l, err := NewLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	l.Info("", "CC Babysitter start")
	l.Auto("api: the one", "the background copy ended", "resumed as background 1a2b3c4d. Remote Control is on.")
	l.Debug("api", "resuming: agents listed nothing")
	l.Info("", "quit")

	again, err := NewLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := again.Recent(500, "")
	if len(got) != 3 {
		t.Fatalf("want the 3 entries Activity showed, got %d: %+v", len(got), got)
	}
	if e := got[1]; e.Session != "api: the one" || !e.Automatic || e.Reason != "the background copy ended" || e.Message != "resumed as background 1a2b3c4d. Remote Control is on." {
		t.Fatalf("an entry did not come back as it was: %+v", e)
	}
	again.Info("", "CC Babysitter start")
	if n := len(again.Recent(500, "")); n != 4 {
		t.Fatalf("the new start follows the old entries: %d", n)
	}
}

// Only the newest 500 come back, however long the file has grown, and the
// file is kept from growing without end.
func TestActivityKeepsTheNewest500(t *testing.T) {
	dir := t.TempDir()
	l, err := NewLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1300; i++ {
		l.Info("", "line "+strconv.Itoa(i))
	}
	again, err := NewLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := again.Recent(1000, "")
	if len(got) != 500 {
		t.Fatalf("want 500 entries, got %d", len(got))
	}
	if got[0].Message != "line 800" || got[499].Message != "line 1299" {
		t.Fatalf("want lines 800 to 1299, got %q to %q", got[0].Message, got[499].Message)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "activity.jsonl"))
	if lines := countLines(data); lines > 1000 {
		t.Fatalf("activity.jsonl keeps %d lines", lines)
	}
}

// A file that is missing, or has lines that cannot be read, never stops a
// start: what can be read comes back.
func TestActivityWithABrokenFileStillStarts(t *testing.T) {
	dir := t.TempDir()
	good := `{"time":"2026-12-20T10:00:00Z","level":"INFO","automatic":false,"message":"kept"}`
	if err := os.WriteFile(filepath.Join(dir, "activity.jsonl"), []byte("not json\n"+good+"\n{\"time\":"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := NewLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := l.Recent(10, "")
	if len(got) != 1 || got[0].Message != "kept" {
		t.Fatalf("want the one readable entry, got %+v", got)
	}
	if _, err := NewLog(filepath.Join(t.TempDir(), "fresh")); err != nil {
		t.Fatalf("a folder with no file: %v", err)
	}
}

func countLines(b []byte) int {
	n := 0
	for _, c := range b {
		if c == '\n' {
			n++
		}
	}
	return n
}

// The first start of this version, after one that kept Activity in memory
// only, brings the history in from log.txt, debugging lines left out, and
// writes activity.jsonl from then on.
func TestActivityComesInFromAnOlderLogOnce(t *testing.T) {
	dir := t.TempDir()
	old := "2026-12-19 10:00:00 INFO  CC Babysitter 0.14.0 start, pid 7\n" +
		"2026-12-19 10:01:00 DEBUG api: resuming: agents listed nothing\n" +
		"2026-12-19 10:01:01 INFO  api: resumed as background 1a2b3c4d. Remote Control is on. [automatic: the background copy ended]\n" +
		"not a log line\n" +
		"2026-12-19 10:02:00 INFO  quit\n"
	if err := os.WriteFile(filepath.Join(dir, "log.txt"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := NewLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := l.Recent(10, "")
	if len(got) != 3 {
		t.Fatalf("want the 3 lines Activity showed, got %+v", got)
	}
	if e := got[1]; !e.Automatic || e.Reason != "the background copy ended" || e.Message != "api: resumed as background 1a2b3c4d. Remote Control is on." {
		t.Fatalf("the automatic line did not come in as it was: %+v", e)
	}
	l.Info("", "CC Babysitter 0.15.0 start")
	again, err := NewLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(again.Recent(10, "")); n != 4 {
		t.Fatalf("after the next restart, want the 3 old lines and the new start, got %d", n)
	}
	fi, err := os.Stat(filepath.Join(dir, "activity.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("activity.jsonl mode %v, want 0600", fi.Mode().Perm())
	}
}
