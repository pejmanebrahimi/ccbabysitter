package supervise

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/observe"
	"ccbabysitter.dev/ccbabysitter/internal/state"
)

const (
	backID    = "11111111-2222-4333-8444-5555555555e0"
	backOther = "22222222-2222-4333-8444-5555555555e1"
)

func resumedInBackground(f *fixture) bool {
	return strings.Contains(strings.Join(f.r.CallList(), "\n"), "--resume")
}

// Back to Desktop stops the copy and keeps the session babysat: it waits,
// is not brought back and does not keep the computer awake, however long
// it takes, and is babysat in Desktop once it runs there.
func TestBackKeepsTheSessionBabysat(t *testing.T) {
	f, s, clock := handBackFixture(t, backID, backOther, claude.HostDesktop, nil)
	res := s.Back(backID, ViaPage)
	if !res.OK || !strings.Contains(res.Message, "stays babysat") {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(strings.Join(f.r.CallList(), "\n"), "stop ") {
		t.Fatalf("the copy is stopped: %v", f.r.CallList())
	}
	// A pass that still sees the stopped copy on its way out keeps it.
	s.reconcileForTest(f.d.Obs.Current())
	w, ok := firstWatch(s)
	if !ok || w.State != StateHandedBack || w.HandedBackTo != claude.HostDesktop || !w.CanUnbabysit || w.CanStop {
		t.Fatalf("%+v", w)
	}

	stopTheCopy(f)
	f.d.Obs.RefreshNow()
	for i := 0; i < 5; i++ {
		clock.add(24 * time.Hour)
		f.d.Obs.RefreshNow()
		s.reconcileForTest(f.d.Obs.Current())
	}
	if resumedInBackground(f) {
		t.Fatalf("a session handed back is not brought back: %v", f.r.CallList())
	}
	v := s.View()
	if len(v.Watches) != 1 || v.Watches[0].State != StateHandedBack || v.KeepAwake.ActiveWatches != 0 {
		t.Fatalf("it waits, and nothing keeps the computer awake for it: %+v %+v", v.Watches, v.KeepAwake)
	}
	for _, p := range v.NotRunning {
		if p.ID == backID {
			t.Fatalf("a babysat session is not in Not running: %+v", v.NotRunning)
		}
	}

	f.p.SetAlive(12, true)
	f.setFiles(desktopSession(12, backID))
	if !waitFor(t, f, func() bool { w, ok := firstWatch(s); return ok && w.State == StateWatching }) {
		w, _ := firstWatch(s)
		t.Fatalf("running in its app, it is babysat as usual: %+v", w)
	}
	w, _ = firstWatch(s)
	if w.HandedBackTo != "" || !w.HandedBackAt.IsZero() || w.OriginHost != claude.HostDesktop || w.PromiseState != "inplace" {
		t.Fatalf("%+v", w)
	}

	// It is protected again: gone from Desktop, it comes back.
	f.p.SetAlive(12, false)
	f.setFiles()
	f.writeTranscript(t, "/home/dev/ws", backID)
	if !waitFor(t, f, func() bool { clock.add(2 * time.Second); return resumedInBackground(f) }) {
		t.Fatalf("%v", f.r.CallList())
	}
}

// A stop that failed changes nothing.
func TestAFailedBackKeepsTheCopyBabysat(t *testing.T) {
	_, s, _ := handBackFixture(t, backID, backOther, claude.HostVSCode, errors.New("exit 1"))
	if res := s.Back(backID, ViaPage); res.OK {
		t.Fatalf("%+v", res)
	}
	if w, ok := firstWatch(s); !ok || w.State != StateInBackground || w.HandedBackTo != "" || w.PromiseState != "fallback" {
		t.Fatalf("%+v", w)
	}
}

// Back to Terminal opens a terminal on the session in its folder, after
// the copy is stopped. A terminal that cannot be opened leaves the command.
func TestBackToATerminal(t *testing.T) {
	for _, openErr := range []error{nil, errors.New("no terminal program was found on PATH")} {
		f, s, _ := handBackFixture(t, backID, backOther, claude.HostTerminal, nil)
		copyEndsWhenStopped(f)
		var opened []string
		s.ask(func(context.Context) Result {
			s.deps.OpenResumeTerminal = func(dir, id string) (string, error) {
				if !strings.Contains(strings.Join(f.r.CallList(), "\n"), "stop ") {
					t.Error("the terminal opened before the copy was stopped")
				}
				opened = append(opened, dir+" "+id)
				return "Terminal", openErr
			}
			return Result{OK: true}
		})
		res := s.Back(backID, ViaPage)
		if len(opened) != 1 || opened[0] != "/home/dev/ws "+backID {
			t.Fatalf("%q", opened)
		}
		if openErr == nil && (!res.OK || !strings.Contains(res.Message, "Opened Terminal")) {
			t.Fatalf("%+v", res)
		}
		if openErr != nil && (!res.OK || !strings.Contains(res.Message, "claude --resume "+backID)) {
			t.Fatalf("the copy was stopped, so it says how to go on: %+v", res)
		}
		if w, ok := firstWatch(s); !ok || w.State != StateHandedBack || w.HandedBackTo != claude.HostTerminal {
			t.Fatalf("%+v", w)
		}
	}
}

// Only a babysat session our copy carries goes back, and one from a
// terminal only where a terminal can be opened. Nothing is stopped then.
func TestBackRefuses(t *testing.T) {
	f, s, _ := handBackFixture(t, backID, backOther, claude.HostTerminal, nil)
	if res := s.Back(backID, ViaPage); res.OK {
		t.Fatalf("no terminal can be opened here: %+v", res)
	}
	if res := s.Back(backOther, ViaPage); res.OK || res.Message != BackRefused {
		t.Fatalf("%+v", res)
	}
	if strings.Contains(strings.Join(f.r.CallList(), "\n"), "stop ") {
		t.Fatalf("%v", f.r.CallList())
	}
}

// A copy started after the hand-back is the session running again; the one
// being stopped, which started before, is not.
func TestAHandBackEndsInTheBackgroundToo(t *testing.T) {
	f, s, clock := handBackFixture(t, backID, backOther, claude.HostDesktop, nil)
	if res := s.Back(backID, ViaPage); !res.OK {
		t.Fatal(res.Message)
	}
	started := strconv.FormatInt(clock.Now().Add(time.Minute).UnixMilli(), 10)
	f.setFiles([]byte(strings.Replace(string(bgSession(9, backID, "b")), "{", `{"startedAt":`+started+",", 1)))
	if !waitFor(t, f, func() bool { w, ok := firstWatch(s); return ok && w.State == StateInBackground }) {
		w, _ := firstWatch(s)
		t.Fatalf("%+v", w)
	}
}

// Unbabysit lets a waiting session go.
func TestUnbabysitWhileHandedBack(t *testing.T) {
	f, s, _ := handBackFixture(t, backID, backOther, claude.HostDesktop, nil)
	if res := s.Back(backID, ViaPage); !res.OK {
		t.Fatal(res.Message)
	}
	stopTheCopy(f)
	if res := s.Unbabysit(backID, ViaPage); !res.OK {
		t.Fatal(res.Message)
	}
	if v := s.View(); len(v.Watches) != 0 {
		t.Fatalf("%+v", v.Watches)
	}
}

func TestDecideLeavesAHandedBackWatchAlone(t *testing.T) {
	w := state.Watch{SessionID: backID, PromiseState: "inplace", HandedBackTo: claude.HostDesktop}
	if got := Decide(w, observe.Snapshot{}, 50); got != None {
		t.Fatalf("%v", got)
	}
}

// A copy that runs on after its stop was not stopped, so the session goes
// back to being carried by it rather than waiting unprotected.
func TestAHandBackWhoseCopyRunsOnIsUndone(t *testing.T) {
	f, s, clock := handBackFixture(t, backID, backOther, claude.HostDesktop, nil)
	if res := s.Back(backID, ViaPage); !res.OK {
		t.Fatal(res.Message)
	}
	clock.add(handBackSettle - time.Second)
	s.reconcileForTest(f.d.Obs.Current())
	if w, _ := firstWatch(s); w.State != StateHandedBack {
		t.Fatalf("%+v", w)
	}
	clock.add(time.Second)
	s.reconcileForTest(f.d.Obs.Current())
	if w, _ := firstWatch(s); w.State != StateInBackground {
		t.Fatalf("%+v", w)
	}
}

// A terminal that could not be opened is known before the copy is stopped.
func TestBackChecksTheTerminalFirst(t *testing.T) {
	f, s, _ := handBackFixture(t, backID, backOther, claude.HostTerminal, nil)
	s.ask(func(context.Context) Result {
		s.deps.OpenResumeTerminal = func(string, string) (string, error) { t.Error("opened"); return "", nil }
		s.deps.CheckResumeTerminal = func(string, string) error { return errors.New("the session's folder is not there any more") }
		return Result{OK: true}
	})
	if res := s.Back(backID, ViaPage); res.OK || !strings.Contains(res.Message, "left running") {
		t.Fatalf("%+v", res)
	}
	if strings.Contains(strings.Join(f.r.CallList(), "\n"), "stop ") {
		t.Fatalf("%v", f.r.CallList())
	}
	if w, _ := firstWatch(s); w.State != StateInBackground {
		t.Fatalf("%+v", w)
	}
}

// A session deleted in Claude Desktop cannot be opened there, so its copy is
// not stopped for it.
func TestBackToDesktopRefusesADeletedSession(t *testing.T) {
	f, s, _ := handBackFixture(t, backID, backOther, claude.HostDesktop, nil)
	records := filepath.Join(t.TempDir(), "acct", "org")
	if err := os.MkdirAll(records, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(records, "deleted_"+backID), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.ask(func(context.Context) Result {
		s.deps.DesktopSessionsDir = filepath.Dir(filepath.Dir(records))
		return Result{OK: true}
	})
	if res := s.Back(backID, ViaPage); res.OK || !strings.Contains(res.Message, "deleted in Claude Desktop") {
		t.Fatalf("%+v", res)
	}
	if strings.Contains(strings.Join(f.r.CallList(), "\n"), "stop ") {
		t.Fatalf("%v", f.r.CallList())
	}
}

// A session deleted in Claude Desktop while it waits there is let go.
func TestAHandedBackSessionDeletedInDesktopIsLetGo(t *testing.T) {
	f, s, clock := handBackFixture(t, backID, backOther, claude.HostDesktop, nil)
	records := filepath.Join(t.TempDir(), "acct", "org")
	if err := os.MkdirAll(records, 0o755); err != nil {
		t.Fatal(err)
	}
	s.ask(func(context.Context) Result {
		s.deps.DesktopSessionsDir = filepath.Dir(filepath.Dir(records))
		return Result{OK: true}
	})
	if res := s.Back(backID, ViaPage); !res.OK {
		t.Fatal(res.Message)
	}
	stopTheCopy(f)
	f.d.Obs.RefreshNow()
	if err := os.WriteFile(filepath.Join(records, "deleted_"+backID), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	clock.add(handBackLook)
	s.reconcileForTest(f.d.Obs.Current())
	if v := s.View(); len(v.Watches) != 0 {
		t.Fatalf("%+v", v.Watches)
	}
}

// A session started in the background has no app to go back to.
func TestBackOfABackgroundSession(t *testing.T) {
	f, s, _ := handBackFixture(t, backID, backOther, claude.HostBackground, nil)
	s.ask(func(context.Context) Result { s.find(backID).PromiseState = "inplace"; return Result{OK: true} })
	if res := s.Back(backID, ViaCLI); res.OK || res.Message != BackNoApp {
		t.Fatalf("%+v", res)
	}
	if strings.Contains(strings.Join(f.r.CallList(), "\n"), "stop ") {
		t.Fatalf("%v", f.r.CallList())
	}
}

// copyEndsWhenStopped makes the fixture's copy end once it is stopped.
func copyEndsWhenStopped(f *fixture) {
	f.r.SetRespond(func(args []string) (string, error) {
		switch args[0] {
		case "agents":
			return "[]", nil
		case "stop":
			f.p.SetAlive(9, false)
		}
		return "", nil
	})
}

// No terminal opens on a session whose stopped copy has not ended yet: two
// copies would run. The answer gives the command for later.
func TestBackToATerminalWaitsForTheCopyToEnd(t *testing.T) {
	was := copyGoneWait
	copyGoneWait = 300 * time.Millisecond
	t.Cleanup(func() { copyGoneWait = was })
	_, s, _ := handBackFixture(t, backID, backOther, claude.HostTerminal, nil)
	s.ask(func(context.Context) Result {
		s.deps.OpenResumeTerminal = func(string, string) (string, error) { t.Error("opened"); return "", nil }
		return Result{OK: true}
	})
	if res := s.Back(backID, ViaPage); !res.OK || !strings.Contains(res.Message, "has not ended yet") || !strings.Contains(res.Message, "--resume") {
		t.Fatalf("%+v", res)
	}
}
