package supervise

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/hosts"
	"ccbabysitter.dev/ccbabysitter/internal/observe"
	"ccbabysitter.dev/ccbabysitter/internal/state"
)

// A session stuck because Claude Code did not trust its folder comes back
// by itself once the folder is trusted, as when the person answered Yes in
// a terminal, without waiting for Try again, and Activity says so.
func TestAStuckSessionComesBackOnceItsFolderIsTrusted(t *testing.T) {
	id := "5b5b5b5b-0000-4000-8000-000000000002"
	sf := newStartFixture(t, false, func(args []string) (string, error) {
		a := strings.Join(args, " ")
		switch {
		case a == "agents --json":
			return "[]", nil
		case strings.HasPrefix(a, "--bg --resume"):
			return "backgrounded \u00b7 5b5b5b5b \u00b7 demo-a3", nil
		}
		return "", nil
	})
	sf.f.writeTranscript(t, sf.project, id)
	sf.s.addWatchForTest(state.Watch{SessionID: id, ShortID: "5b5b5b5b", Name: "demo-a3", Cwd: sf.project,
		OriginHost: claude.HostDesktop, PromiseState: "inplace", HasSavedOptions: true,
		Paused: true, PauseReason: UntrustedPause + ": Resume did not start: Workspace not trusted."})
	at := time.Now()
	sf.s.reconcileForTest(observe.Snapshot{At: at.Add(time.Second)})
	if n := countCalls(sf.f, "--bg --resume "); n != 0 {
		t.Fatalf("resumed before the folder was trusted: %v", sf.f.r.CallList())
	}
	sf.trust(t, sf.project)
	// The folder is looked at again at most every trustRecheck; the test
	// does not wait that out.
	sf.s.trustRecheckAt = time.Time{}
	for i := 2; i <= 5; i++ {
		sf.s.reconcileForTest(observe.Snapshot{At: at.Add(time.Duration(i) * time.Second)})
	}
	if n := countCalls(sf.f, "--bg --resume "); n == 0 {
		t.Fatalf("not brought back once trusted: %v", sf.f.r.CallList())
	}
	said := false
	for _, e := range sf.f.d.Log.Recent(30, "") {
		if e.Automatic && e.Reason == "its folder is trusted now" {
			said = true
		}
	}
	if !said {
		t.Fatalf("Activity does not say why it was brought back: %v", sf.f.d.Log.Recent(30, ""))
	}
}

// A folder the claude CLI does not trust does not become trusted a few
// seconds later, so the first "Workspace not trusted" answer makes the
// session stuck at once, without two more tries, and Activity says the
// session is not running anywhere and what it needs.
func TestAnUntrustedFolderStopsTheRescueAtOnce(t *testing.T) {
	id := "5b5b5b5b-0000-4000-8000-000000000001"
	f := newFixture(t, func(args []string) (string, error) {
		a := strings.Join(args, " ")
		switch {
		case a == "agents --json":
			return "[]", nil
		case strings.HasPrefix(a, "--bg --resume"):
			return "Workspace not trusted. Run `claude` in /home/dev/ws once and accept the trust prompt, then retry.", errors.New("exit status 1")
		}
		return "", nil
	})
	f.writeTranscript(t, "/home/dev/ws", id)
	s := New(*f.d)
	s.addWatchForTest(state.Watch{SessionID: id, ShortID: "5b5b5b5b", Name: "demo-a3", Cwd: "/home/dev/ws",
		OriginHost: claude.HostDesktop, PromiseState: "inplace", HasSavedOptions: true})
	at := time.Now()
	for i := 1; i <= 40; i++ {
		s.reconcileForTest(observe.Snapshot{At: at.Add(time.Duration(i) * time.Second)})
	}
	if n := countCalls(f, "--bg --resume "); n != 1 {
		t.Fatalf("want one try, got %d: %v", n, f.r.CallList())
	}
	w, ok := s.watchForTest(id)
	if !ok || !w.Paused || !strings.Contains(w.PauseReason, "does not trust") {
		t.Fatalf("not stuck with the trust reason: %+v %v", w, ok)
	}
	said := false
	for _, e := range f.d.Log.Recent(20, "") {
		// The command it gives quotes the folder, ready to paste.
		if e.Automatic && strings.Contains(e.Message, "not running anywhere") && strings.Contains(e.Message, hosts.TrustFolderCommand("/home/dev/ws")+", ") {
			said = true
		}
	}
	if !said {
		t.Fatalf("Activity does not say the session is not running anywhere: %v", f.d.Log.Recent(20, ""))
	}
}

// On a machine with no display, TrustFolder answers Claude Code's question
// whether to trust the folder with Yes, as New session does, and a session
// stuck there for it comes back.
func TestTrustFolderOnAServerAnswersTheQuestion(t *testing.T) {
	id := "5b5b5b5b-0000-4000-8000-000000000003"
	sf := newStartFixture(t, true, func(args []string) (string, error) {
		a := strings.Join(args, " ")
		switch {
		case a == "agents --json":
			return "[]", nil
		case strings.HasPrefix(a, "--bg --resume"):
			return "backgrounded \u00b7 5b5b5b5b", nil
		}
		return "", nil
	})
	sf.f.writeTranscript(t, sf.project, id)
	sf.s.addWatchForTest(state.Watch{SessionID: id, ShortID: "5b5b5b5b", Cwd: sf.project,
		OriginHost: claude.HostBackground, PromiseState: "inplace", HasSavedOptions: true,
		Paused: true, PauseReason: UntrustedPause + ": Workspace not trusted."})
	opened := ""
	sf.s.deps.OpenTrustTerminal = func(dir string) (string, error) { opened = dir; return "Terminal", nil }
	res := sf.s.TrustFolder(sf.project, ViaPage)
	if !res.OK || len(sf.accept) != 1 || sf.accept[0] != sf.project || opened != "" {
		t.Fatalf("%+v, answered %v, opened %q", res, sf.accept, opened)
	}
	sf.s.reconcileForTest(observe.Snapshot{At: time.Now().Add(time.Second)})
	if n := countCalls(sf.f, "--bg --resume "); n == 0 {
		t.Fatalf("the stuck session was not brought back: %v", sf.f.r.CallList())
	}
}

// On a machine with a display, TrustFolder opens a terminal in the folder
// with Claude Code running, for the person to answer, and says what to do.
func TestTrustFolderWithADisplayOpensATerminal(t *testing.T) {
	sf := newStartFixture(t, false, nil)
	opened := ""
	sf.s.deps.OpenTrustTerminal = func(dir string) (string, error) { opened = dir; return "Terminal", nil }
	res := sf.s.TrustFolder(sf.project, ViaPage)
	if !res.OK || opened != sf.project || len(sf.accept) != 0 || !strings.Contains(res.Message, "Answer Yes") {
		t.Fatalf("%+v, opened %q, answered %v", res, opened, sf.accept)
	}
}

// A folder trusted already needs nothing, and the home folder is refused.
func TestTrustFolderRefusesOrSkips(t *testing.T) {
	sf := newStartFixture(t, true, nil)
	sf.trust(t, sf.project)
	if res := sf.s.TrustFolder(sf.project, ViaPage); !res.OK || len(sf.accept) != 0 || !strings.Contains(res.Message, "already") {
		t.Fatalf("trusted already: %+v %v", res, sf.accept)
	}
	sf.f.d.Home = sf.project
	sf.s.deps.Home = sf.project
	if res := sf.s.TrustFolder(sf.project, ViaPage); res.OK {
		t.Fatalf("the home folder was trusted: %+v", res)
	}
}

// A watch stuck because its folder is not trusted is not stuck any more
// once its session runs again in its app, as when the person opens it
// there: it is watched as before, without a resume, and Activity says so.
func TestAStuckSessionOpenedAgainInItsAppIsWatchedAgain(t *testing.T) {
	id := "5b5b5b5b-0000-4000-8000-000000000009"
	f := newFixture(t, func([]string) (string, error) { return "[]", nil })
	f.writeTranscript(t, "/home/dev/ws", id)
	s := New(*f.d)
	s.addWatchForTest(state.Watch{SessionID: id, ShortID: "5b5b5b5b", Name: "demo-a3", Cwd: "/home/dev/ws",
		OriginHost: claude.HostDesktop, PromiseState: "inplace", HasSavedOptions: true,
		Paused: true, PauseReason: UntrustedPause + ": Resume did not start: Workspace not trusted."})
	s.reconcileForTest(observe.Snapshot{At: time.Now(), Sessions: []claude.Session{{ID: id, ShortID: "5b5b5b5b", Host: claude.HostDesktop}}})
	w, _ := s.watchForTest(id)
	if w.Paused || w.PauseReason != "" {
		t.Fatalf("still stuck while it runs in its app: %+v", w)
	}
	if n := countCalls(f, "--bg --resume "); n != 0 {
		t.Fatalf("resumed a session that runs: %v", f.r.CallList())
	}
	said := false
	for _, e := range f.d.Log.Recent(20, "") {
		if e.Automatic && e.Reason == "its session runs again" {
			said = true
		}
	}
	if !said {
		t.Fatalf("Activity does not say why: %v", f.d.Log.Recent(20, ""))
	}
}

// A saved conversation that is gone from disk does not come back a few
// seconds later either. When the claude CLI refuses a resume for that,
// the first answer ends the session's babysitting, without two more tries
// or a Stuck card behind a Try again that cannot work, and Activity says
// why the session cannot come back.
func TestAConversationGoneFromDiskEndsTheRescueAtOnce(t *testing.T) {
	id := "5b5b5b5b-0000-4000-8000-000000000009"
	f := newFixture(t, func(args []string) (string, error) {
		a := strings.Join(args, " ")
		switch {
		case a == "agents --json":
			return "[]", nil
		case strings.HasPrefix(a, "--bg --resume"):
			// The CLI's own words, as Claude Code 2.1.345 prints them.
			return "This session's saved conversation is no longer on disk (it ended while the background service was off, and old transcripts are cleaned up), so there is nothing to resume.", errors.New("exit status 1")
		}
		return "", nil
	})
	f.writeTranscript(t, "/home/dev/ws", id)
	s := New(*f.d)
	s.addWatchForTest(state.Watch{SessionID: id, ShortID: "5b5b5b5b", Name: "demo-a9", Cwd: "/home/dev/ws",
		OriginHost: claude.HostBackground, PromiseState: "inplace", HasSavedOptions: true})
	at := time.Now()
	for i := 1; i <= 40; i++ {
		s.reconcileForTest(observe.Snapshot{At: at.Add(time.Duration(i) * time.Second)})
	}
	if n := countCalls(f, "--bg --resume "); n != 1 {
		t.Fatalf("want one try, got %d: %v", n, f.r.CallList())
	}
	if w, ok := s.watchForTest(id); ok {
		t.Fatalf("still babysat: %+v", w)
	}
	said := 0
	for _, e := range f.d.Log.Recent(20, "") {
		if e.Automatic && e.Reason == GoneFromDiskReason && e.Session == "demo-a9" &&
			e.Message == "demo-a9 cannot come back: the claude CLI says its saved conversation is no longer on disk, so it is no longer babysat." {
			said++
		}
	}
	if said != 1 {
		t.Fatalf("Activity does not say once why it cannot come back: %v", f.d.Log.Recent(20, ""))
	}
}

// A session's folder that was deleted, such as a worktree removed after
// its work was done, does not come back a few seconds later. The first
// resume refused for it makes the session stuck at once, without two more
// tries, and neither the reason nor Activity offers a "Run by hand"
// command, since that command starts by going into the same folder.
func TestAFolderGoneStopsTheRescueAtOnce(t *testing.T) {
	// A program that could not be started in a missing folder: Linux and
	// macOS name the folder, Windows names the program.
	t.Run("chdir", func(t *testing.T) { folderGoneStopsAtOnce(t, "chdir", "") })
	t.Run("fork-exec", func(t *testing.T) { folderGoneStopsAtOnce(t, "fork/exec", `C:\claude.exe`) })
}

func folderGoneStopsAtOnce(t *testing.T, op, path string) {
	id := "5b5b5b5b-0000-4000-8000-00000000000a"
	gone := filepath.Join(t.TempDir(), "removed-worktree")
	if path == "" {
		path = gone
	}
	f := newFixture(t, func(args []string) (string, error) {
		a := strings.Join(args, " ")
		switch {
		case a == "agents --json":
			return "[]", nil
		case strings.HasPrefix(a, "--bg --resume"):
			return "", &fs.PathError{Op: op, Path: path, Err: errors.New("the folder is missing")}
		}
		return "", nil
	})
	f.writeTranscript(t, gone, id)
	s := New(*f.d)
	s.addWatchForTest(state.Watch{SessionID: id, ShortID: "5b5b5b5b", Name: "demo-a10", Cwd: gone,
		OriginHost: claude.HostBackground, PromiseState: "inplace", HasSavedOptions: true})
	at := time.Now()
	for i := 1; i <= 40; i++ {
		s.reconcileForTest(observe.Snapshot{At: at.Add(time.Duration(i) * time.Second)})
	}
	if n := countCalls(f, "--bg --resume "); n != 1 {
		t.Fatalf("want one try, got %d: %v", n, f.r.CallList())
	}
	w, ok := s.watchForTest(id)
	if !ok || !w.Paused || !strings.HasPrefix(w.PauseReason, FolderGonePause) {
		t.Fatalf("not stuck with the folder reason: %+v %v", w, ok)
	}
	if strings.Contains(w.PauseReason, "Run by hand") {
		t.Fatalf("the reason offers a command that cannot work: %q", w.PauseReason)
	}
	said := false
	for _, e := range f.d.Log.Recent(20, "") {
		if strings.Contains(e.Message, "Run by hand") {
			t.Fatalf("Activity offers a command that cannot work: %q", e.Message)
		}
		if e.Automatic && e.Reason == FolderGonePause && strings.Contains(e.Message, gone) && strings.Contains(e.Message, "not running anywhere") {
			said = true
		}
	}
	if !said {
		t.Fatalf("Activity does not say the folder is gone: %v", f.d.Log.Recent(20, ""))
	}
}

// A program that could not be started while its folder is still there,
// such as a claude binary that went missing, is not taken for a folder
// that is gone: the session is not stuck at the first failure, and the
// line still gives the command to run by hand.
func TestAStartFailureInAnExistingFolderIsNotAFolderGone(t *testing.T) {
	id := "5b5b5b5b-0000-4000-8000-00000000000b"
	dir := t.TempDir()
	f := newFixture(t, func(args []string) (string, error) {
		a := strings.Join(args, " ")
		switch {
		case a == "agents --json":
			return "[]", nil
		case strings.HasPrefix(a, "--bg --resume"):
			return "", &fs.PathError{Op: "fork/exec", Path: "/usr/local/bin/claude", Err: fs.ErrNotExist}
		}
		return "", nil
	})
	f.writeTranscript(t, dir, id)
	s := New(*f.d)
	s.addWatchForTest(state.Watch{SessionID: id, ShortID: "5b5b5b5b", Name: "demo-a11", Cwd: dir,
		OriginHost: claude.HostBackground, PromiseState: "inplace", HasSavedOptions: true})
	// The passes come within the 10 second wait after a failure, so one
	// try is all there is.
	at := time.Now()
	for i := 1; i <= 5; i++ {
		s.reconcileForTest(observe.Snapshot{At: at.Add(time.Duration(i) * time.Second)})
	}
	if n := countCalls(f, "--bg --resume "); n != 1 {
		t.Fatalf("want one try, got %d: %v", n, f.r.CallList())
	}
	w, ok := s.watchForTest(id)
	if !ok || w.Paused || len(w.Failures) != 1 {
		t.Fatalf("want one failure and not stuck: %+v %v", w, ok)
	}
	said := false
	for _, e := range f.d.Log.Recent(20, "") {
		if e.Reason == FolderGonePause {
			t.Fatalf("taken for a folder that is gone: %q", e.Message)
		}
		if e.Automatic && strings.Contains(e.Message, "Run by hand: ") {
			said = true
		}
	}
	if !said {
		t.Fatalf("Activity gives no command to run by hand: %v", f.d.Log.Recent(20, ""))
	}
}
