package supervise

import (
	"strings"
	"sync"
	"testing"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/hosts"
	"ccbabysitter.dev/ccbabysitter/internal/observe"
	"ccbabysitter.dev/ccbabysitter/internal/state"
)

// The reason a babysat session went down, from where it ran and what the
// desktop app looked like the moment it went missing.
func TestCauseFor(t *testing.T) {
	running := AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.1.0"}
	gone := AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"}
	updated := AppsNow{DesktopKnown: true, DesktopVersion: "2.2.0"}
	backNewer := AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.2.0"}
	unknown := AppsNow{DesktopVersion: "installed"}
	for _, c := range []struct {
		host  claude.Host
		apps  AppsNow
		known string
		want  string
	}{
		{claude.HostDesktop, updated, "2.1.0", "Claude Desktop closed and updated from 2.1.0 to 2.2.0"},
		{claude.HostDesktop, backNewer, "2.1.0", "Claude Desktop restarted for an update from 2.1.0 to 2.2.0"},
		{claude.HostDesktop, gone, "2.1.0", "Claude Desktop closed"},
		{claude.HostDesktop, updated, "", "Claude Desktop closed"},
		{claude.HostDesktop, AppsNow{DesktopKnown: true, DesktopVersion: "installed"}, "2.1.0", "Claude Desktop closed"},
		{claude.HostDesktop, running, "2.1.0", "the session ended while Claude Desktop kept running"},
		{claude.HostDesktop, unknown, "2.1.0", ""},
		{claude.HostVSCode, running, "2.1.0", "VS Code closed, or the session ended in it"},
		{claude.HostTerminal, running, "", "its terminal or SSH connection closed, or the session was quit"},
		{claude.HostBackground, running, "", "the background copy ended"},
		{claude.HostOther, running, "", ""},
	} {
		if got := causeFor(c.host, c.apps, c.known); got != c.want {
			t.Errorf("causeFor(%v, %+v, %q) = %q, want %q", c.host, c.apps, c.known, got, c.want)
		}
	}
}

// fakeApps is a desktop app a test can change while the loop reads it.
type fakeApps struct {
	mu  sync.Mutex
	now AppsNow
}

func (a *fakeApps) get() AppsNow {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.now
}

func (a *fakeApps) set(now AppsNow) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// desktopFixture babysits the given sessions, running in Claude Desktop
// 2.1.0, with resumes that succeed.
func desktopFixture(t *testing.T, ids ...string) (*fixture, *Supervisor, *fakeApps) {
	t.Helper()
	f := newFixture(t, nil)
	f.r.SetRespond(func(args []string) (string, error) {
		a := strings.Join(args, " ")
		switch {
		case a == "agents --json":
			return "[]", nil
		case strings.HasPrefix(a, "--bg --resume"):
			id := args[2]
			return "backgrounded \u00b7 " + id[:8] + " \u00b7 demo", nil
		}
		return "", nil
	})
	f.d.Env = func() hosts.Env {
		return hosts.Env{Platform: "darwin", CLIFound: true, CLIPresent: true, DesktopInstalled: true, DesktopRunning: true, DesktopVersion: "2.1.0"}
	}
	apps := &fakeApps{now: AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.1.0"}}
	f.d.Apps = apps.get
	// These tests run on the real clock, so Desktop is given a moment to
	// come back rather than the usual seconds.
	f.d.DesktopSettle = 200 * time.Millisecond
	var files [][]byte
	for i, id := range ids {
		f.writeTranscript(t, "/home/dev/ws", id)
		f.p.SetAlive(10+i, true)
		files = append(files, sess(10+i, id, "interactive", "claude-desktop", ""))
	}
	f.setFiles(files...)
	f.d.Obs.RefreshNow()
	s, _, _ := newSup(t, f)
	for _, id := range ids {
		if res := s.Babysit(id, false, ViaPage); !res.OK {
			t.Fatal(res.Message)
		}
	}
	return f, s, apps
}

func activity(f *fixture) []state.Entry { return f.d.Log.Recent(100, "") }

func hasEntry(f *fixture, match func(state.Entry) bool) bool {
	for _, e := range activity(f) {
		if match(e) {
			return true
		}
	}
	return false
}

// An update of Claude Desktop that closes two babysat sessions is named
// once for both as the first is brought back, and each rescue gives it as
// its reason.
func TestDesktopUpdateIsNamedOnceForAllItsSessions(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-000000000001"
	b := "bbbbbbbb-0000-4000-8000-000000000001"
	f, _, apps := desktopFixture(t, a, b)
	apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.2.0"})
	f.p.SetAlive(10, false)
	f.p.SetAlive(11, false)
	f.setFiles()
	reason := "Claude Desktop closed and updated from 2.1.0 to 2.2.0"
	if !waitFor(t, f, func() bool {
		n := 0
		for _, e := range activity(f) {
			if e.Automatic && e.Reason == reason {
				n++
			}
		}
		return n == 2
	}) {
		t.Fatalf("both rescues give the update as their reason: %v", activity(f))
	}
	groups := 0
	for _, e := range activity(f) {
		if e.Message == reason+": 2 babysat sessions went down." {
			groups++
		}
	}
	if groups != 1 {
		t.Fatalf("one line names the update for both sessions, got %d: %v", groups, activity(f))
	}
}

// Desktop that looked closed and comes back with a new version had
// restarted for an update, and Activity says so once.
func TestDesktopThatComesBackNewerWasAnUpdate(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-000000000002"
	f, _, apps := desktopFixture(t, a)
	apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"})
	f.p.SetAlive(10, false)
	f.setFiles()
	if !waitFor(t, f, func() bool {
		return hasEntry(f, func(e state.Entry) bool { return e.Automatic && e.Reason == "Claude Desktop closed" })
	}) {
		t.Fatalf("the rescue gives the closed app as its reason: %v", activity(f))
	}
	apps.set(AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.2.0"})
	want := "Claude Desktop is back, updated from 2.1.0 to 2.2.0."
	if !waitFor(t, f, func() bool { return hasEntry(f, func(e state.Entry) bool { return e.Message == want }) }) {
		t.Fatalf("no follow-up line: %v", activity(f))
	}
}

// resumeWithRC is a CLI that lists nothing and brings back each session it
// resumes as a background copy with Remote Control on, so a resume ends
// without waiting on a clock the test holds still.
func resumeWithRC(f *fixture) func(args []string) (string, error) {
	var copies [][]byte
	return func(args []string) (string, error) {
		a := strings.Join(args, " ")
		if a == "agents --json" {
			return "[]", nil
		}
		if strings.HasPrefix(a, "--bg --resume") {
			id, pid := args[2], 20+len(copies)
			f.p.SetAlive(pid, true)
			copies = append(copies, bgSession(pid, id, "b"))
			f.setFiles(copies...)
			return "backgrounded \u00b7 " + id[:8] + " \u00b7 demo", nil
		}
		return "", nil
	}
}

// handDesktop is a machine whose clock and passes the test drives, with
// the given sessions babysat in Claude Desktop 2.1.0 and a CLI whose resume
// brings each one back in the background.
func handDesktop(t *testing.T, ids ...string) (*fixture, *Supervisor, *fakeApps, *time.Time) {
	t.Helper()
	f := newFixture(t, nil)
	f.r.SetRespond(resumeWithRC(f))
	apps := &fakeApps{now: AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.1.0"}}
	f.d.Apps = apps.get
	clock := time.Date(2026, 10, 8, 3, 0, 0, 0, time.UTC)
	f.d.Now = func() time.Time { return clock }
	s := New(*f.d)
	for _, id := range ids {
		f.writeTranscript(t, "/home/dev/ws", id)
		s.addWatchForTest(state.Watch{SessionID: id, ShortID: id[:8], Cwd: "/home/dev/ws",
			OriginHost: claude.HostDesktop, PromiseState: "inplace", HasSavedOptions: true})
	}
	return f, s, apps, &clock
}

// pass moves the clock on and runs one pass over the given sessions.
func pass(s *Supervisor, clock *time.Time, running ...claude.Session) {
	*clock = clock.Add(10 * time.Second)
	s.reconcileForTest(observe.Snapshot{At: *clock, Sessions: running})
}

func inDesktop(id string) claude.Session { return claude.Session{ID: id, Host: claude.HostDesktop} }

func inBackground(id string) claude.Session {
	return claude.Session{ID: id, Host: claude.HostBackground}
}

// Claude Desktop ends its sessions a moment before it quits to update, and
// can be running the new version again a few seconds later. Sessions that
// went down together are brought back once it has had time to do either,
// all with the reason the last look gives, under one line.
func TestSessionsDesktopEndsToUpdateShareOneReason(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-000000000009"
	b := "bbbbbbbb-0000-4000-8000-000000000009"
	c := "cccccccc-0000-4000-8000-000000000009"
	f, s, apps, clock := handDesktop(t, a, b, c)
	pass(s, clock, inDesktop(a), inDesktop(b), inDesktop(c))
	// step runs a pass d later, with every session brought back so far
	// running in the background.
	step := func(d time.Duration) {
		*clock = clock.Add(d)
		var running []claude.Session
		for _, id := range []string{a, b, c} {
			if countCalls(f, "--bg --resume "+id) > 0 {
				running = append(running, inBackground(id))
			}
		}
		s.reconcileForTest(observe.Snapshot{At: *clock, Sessions: running})
	}
	// The sessions end while the old version still runs, then it quits,
	// then the new version runs.
	step(time.Second)
	step(time.Second)
	apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.2.0"})
	step(time.Second)
	apps.set(AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.2.0"})
	for i := 0; i < 12; i++ {
		step(time.Second)
	}
	reason := "Claude Desktop restarted for an update from 2.1.0 to 2.2.0"
	rescues, groups := 0, 0
	for _, e := range activity(f) {
		if e.Automatic && strings.HasPrefix(e.Message, "resumed as background") {
			if e.Reason != reason {
				t.Errorf("rescue of %s says %q", e.Session, e.Reason)
			}
			rescues++
		}
		if e.Message == reason+": 3 babysat sessions went down." {
			groups++
		}
	}
	if rescues != 3 || groups != 1 {
		t.Fatalf("want 3 rescues under one line, got %d and %d: %v", rescues, groups, activity(f))
	}
}

// Claude Desktop that closes and opens its own sessions again before any is
// brought back needed nothing from anybody, and Activity says nothing
// about it.
func TestDesktopThatReopensItsSessionsGetsNoLine(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-000000000004"
	b := "bbbbbbbb-0000-4000-8000-000000000004"
	f, s, apps, clock := handDesktop(t, a, b)
	pass(s, clock, inDesktop(a), inDesktop(b))
	apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"})
	pass(s, clock)
	apps.set(AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.2.0"})
	pass(s, clock, inDesktop(a), inDesktop(b))
	pass(s, clock, inDesktop(a), inDesktop(b))
	if n := countCalls(f, "--bg --resume "); n != 0 {
		t.Fatalf("nothing is brought back: %v", f.r.CallList())
	}
	for _, e := range activity(f) {
		if strings.Contains(e.Message, "Claude Desktop") || strings.Contains(e.Message, "went down") {
			t.Fatalf("nothing was brought back, so nothing is said: %v", activity(f))
		}
	}
}

// Claude Desktop that looked closed and is back with a new version by the
// time its sessions are brought back had restarted for an update: the
// rescues say so, under one line for both.
func TestDesktopBackNewerBeforeTheRescueNamesTheUpdate(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-000000000005"
	b := "bbbbbbbb-0000-4000-8000-000000000005"
	f, s, apps, clock := handDesktop(t, a, b)
	pass(s, clock, inDesktop(a), inDesktop(b))
	apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"})
	pass(s, clock)
	apps.set(AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.2.0"})
	pass(s, clock)
	pass(s, clock, inBackground(a))
	reason := "Claude Desktop restarted for an update from 2.1.0 to 2.2.0"
	rescues, groups := 0, 0
	for _, e := range activity(f) {
		if e.Automatic && e.Reason == reason {
			rescues++
		}
		if e.Message == reason+": 2 babysat sessions went down." {
			groups++
		}
		if strings.Contains(e.Message, "is back") {
			t.Fatalf("the rescues already named the update: %v", activity(f))
		}
	}
	if rescues != 2 || groups != 1 {
		t.Fatalf("two rescues and one line for both, got %d and %d: %v", rescues, groups, activity(f))
	}
}

// boots is the boot an earlier run of CC Babysitter saved and the boot it
// now starts in, by time and by id, each zero or empty when not known.
type boots struct {
	savedTime, nowTime uint64
	savedID, nowID     string
}

// restartFixture is sessions babysat in host, in promise, by an earlier run
// of CC Babysitter, now started again in another or the same boot, with
// Claude Desktop 2.1.0 running.
func restartFixture(t *testing.T, host claude.Host, promise string, b boots, ids ...string) (*fixture, *Supervisor, *time.Time) {
	t.Helper()
	f := newFixture(t, nil)
	f.r.SetRespond(resumeWithRC(f))
	var watches []state.Watch
	for _, id := range ids {
		f.writeTranscript(t, "/home/dev/ws", id)
		watches = append(watches, state.Watch{SessionID: id, ShortID: id[:8], Cwd: "/home/dev/ws",
			OriginHost: host, PromiseState: promise, HasSavedOptions: true})
	}
	if err := f.d.Store.Save(state.State{Version: "test", Settings: state.DefaultSettings(),
		BootTime: b.savedTime, BootID: b.savedID, Watches: watches}); err != nil {
		t.Fatal(err)
	}
	f.d.BootTime = func() uint64 { return b.nowTime }
	f.d.BootID = func() string { return b.nowID }
	f.d.Apps = func() AppsNow { return AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.1.0"} }
	clock := time.Date(2026, 10, 8, 7, 0, 0, 0, time.UTC)
	f.d.Now = func() time.Time { return clock }
	return f, New(*f.d), &clock
}

// rescueReason is the reason the latest rescue gave.
func rescueReason(t *testing.T, f *fixture) string {
	t.Helper()
	reason, found := "", false
	for _, e := range activity(f) {
		if e.Automatic && strings.HasPrefix(e.Message, "resumed as background") {
			reason, found = e.Reason, true
		}
	}
	if !found {
		t.Fatalf("no rescue: %v", activity(f))
	}
	return reason
}

// A babysat session not seen running since CC Babysitter started went down
// while it was not running, so how the apps look now says nothing about
// why. Only a restart of the computer since the run before is known: by
// another boot id where the system has one, and otherwise by another boot
// time. A session given the plain reason saves no cause for its card.
func TestASessionNotSeenSinceStartOnlyNamesARestart(t *testing.T) {
	const earlier, later = 1_790_000_000, 1_790_050_000
	const plain, restarted = "the process running it exited", "the computer restarted"
	for _, c := range []struct {
		name    string
		host    claude.Host
		promise string
		b       boots
		want    string
	}{
		{"another boot time", claude.HostTerminal, "inplace", boots{savedTime: earlier, nowTime: later}, restarted},
		{"another boot time, Desktop", claude.HostDesktop, "inplace", boots{savedTime: earlier, nowTime: later}, restarted},
		{"another boot id", claude.HostTerminal, "inplace", boots{savedTime: later, nowTime: later, savedID: "boot-a", nowID: "boot-b"}, restarted},
		{"same boot id, clock moved", claude.HostTerminal, "inplace", boots{savedTime: earlier, nowTime: later, savedID: "boot-a", nowID: "boot-a"}, plain},
		{"the same boot time", claude.HostTerminal, "inplace", boots{savedTime: later, nowTime: later + 1}, plain},
		{"the same boot, Desktop running", claude.HostDesktop, "inplace", boots{savedTime: later, nowTime: later}, plain},
		{"the same boot, carried in the background", claude.HostDesktop, "fallback", boots{savedTime: later, nowTime: later}, plain},
		{"no boot saved", claude.HostTerminal, "inplace", boots{nowTime: later}, plain},
		{"boot not known", claude.HostTerminal, "inplace", boots{savedTime: earlier}, plain},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, s, clock := restartFixture(t, c.host, c.promise, c.b, "cccccccc-0000-4000-8000-000000000003")
			pass(s, clock)
			pass(s, clock)
			if got := rescueReason(t, f); got != c.want {
				t.Fatalf("reason %q, want %q", got, c.want)
			}
			st, err := f.d.Store.Load()
			if err != nil {
				t.Fatal(err)
			}
			if want := map[bool]string{true: "", false: c.want}[c.want == plain]; c.promise == "inplace" && st.Watches[0].BackgroundCause != want {
				t.Fatalf("saved cause %q, want %q", st.Watches[0].BackgroundCause, want)
			}
		})
	}
}

// Sessions that went down with the computer are named in one line as the
// first is brought back.
func TestARestartIsNamedOnceForAllItsSessions(t *testing.T) {
	f, s, clock := restartFixture(t, claude.HostTerminal, "inplace", boots{savedTime: 1_790_000_000, nowTime: 1_790_050_000},
		"cccccccc-0000-4000-8000-000000000008", "dddddddd-0000-4000-8000-000000000008")
	pass(s, clock)
	pass(s, clock)
	if !hasEntry(f, func(e state.Entry) bool { return e.Message == "The computer restarted: 2 babysat sessions went down." }) {
		t.Fatalf("no line for both: %v", activity(f))
	}
}

// The boot CC Babysitter starts in is saved, by time and by id, for the
// next start to tell whether the computer restarted in between.
func TestTheBootIsSavedAtStart(t *testing.T) {
	f, _, _ := restartFixture(t, claude.HostTerminal, "inplace",
		boots{savedTime: 1_790_000_000, nowTime: 1_790_050_000, savedID: "boot-a", nowID: "boot-b"}, "cccccccc-0000-4000-8000-000000000006")
	st, err := f.d.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.BootTime != 1_790_050_000 || st.BootID != "boot-b" {
		t.Fatalf("saved boot %d %q", st.BootTime, st.BootID)
	}
}

// Claude Desktop ends its sessions a moment before it quits, so a first
// look can find it still running. The second look, before the rescue,
// replaces that with what it tells: the app closed, or is back newer.
func TestASecondLookTellsMoreAboutDesktop(t *testing.T) {
	for _, c := range []struct {
		name   string
		second AppsNow
		want   string
	}{
		{"closed by then", AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"}, "Claude Desktop closed"},
		{"back newer by then", AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.2.0"}, "Claude Desktop restarted for an update from 2.1.0 to 2.2.0"},
		{"running all along", AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.1.0"}, "the session ended while Claude Desktop kept running"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := "aaaaaaaa-0000-4000-8000-000000000007"
			f, s, apps, clock := handDesktop(t, a)
			pass(s, clock, inDesktop(a))
			pass(s, clock)
			apps.set(c.second)
			pass(s, clock)
			if got := rescueReason(t, f); got != c.want {
				t.Fatalf("reason %q, want %q", got, c.want)
			}
		})
	}
}

// A background copy that ended before it was ever seen running went down
// in the background, whatever Claude Desktop is doing by then.
func TestACopyThatEndsEarlyIsNotBlamedOnDesktop(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-000000000009"
	f, s, apps, clock := handDesktop(t, a)
	pass(s, clock, inDesktop(a))
	apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"})
	pass(s, clock)
	pass(s, clock)
	apps.set(AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.1.0"})
	pass(s, clock)
	pass(s, clock)
	if got := rescueReason(t, f); got != "the background copy ended" {
		t.Fatalf("reason %q, want the background copy ended: %v", got, activity(f))
	}
}

// What is kept about a session's way down goes the moment it is no longer
// babysat.
func TestUnbabysitForgetsTheWayDown(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-00000000000a"
	_, s, _, clock := handDesktop(t, a)
	pass(s, clock, inDesktop(a))
	if res := s.Unbabysit(a, ViaPage); !res.OK {
		t.Fatal(res.Message)
	}
	if s.keptForTest(a) {
		t.Fatal("the session is still remembered after unbabysit")
	}
}

// A paused session is not brought back, so the line for several sessions
// does not count it.
func TestAPausedSessionIsNotCounted(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-00000000000b"
	b := "bbbbbbbb-0000-4000-8000-00000000000b"
	f, s, apps, clock := handDesktop(t, a)
	f.writeTranscript(t, "/home/dev/ws", b)
	s.addWatchForTest(state.Watch{SessionID: b, ShortID: b[:8], Cwd: "/home/dev/ws",
		OriginHost: claude.HostDesktop, PromiseState: "inplace", HasSavedOptions: true, Paused: true})
	pass(s, clock, inDesktop(a), inDesktop(b))
	apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"})
	pass(s, clock)
	pass(s, clock)
	if rescueReason(t, f) != "Claude Desktop closed" || hasEntry(f, func(e state.Entry) bool { return strings.Contains(e.Message, "went down") }) {
		t.Fatalf("one session brought back, and no line for several: %v", activity(f))
	}
}

// Claude Desktop that comes back newer long after it closed tells nothing
// about why it closed.
func TestTheFollowUpGivesUp(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-00000000000c"
	f, s, apps, clock := handDesktop(t, a)
	pass(s, clock, inDesktop(a))
	apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"})
	pass(s, clock)
	pass(s, clock)
	*clock = clock.Add(desktopFollowUpFor)
	pass(s, clock, inBackground(a))
	apps.set(AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.2.0"})
	pass(s, clock, inBackground(a))
	if hasEntry(f, func(e state.Entry) bool { return strings.Contains(e.Message, "is back") }) {
		t.Fatalf("no follow-up after the time is up: %v", activity(f))
	}
}

// Why a session went to the background is saved with it and shown on its
// In background card, from the first rescue on.
func TestTheCauseIsKeptForTheCard(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-00000000000d"
	f, s, apps, clock := handDesktop(t, a)
	pass(s, clock, inDesktop(a))
	apps.set(AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.2.0"})
	pass(s, clock)
	pass(s, clock)
	pass(s, clock, inBackground(a))
	want := "Claude Desktop restarted for an update from 2.1.0 to 2.2.0"
	st, err := f.d.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Watches[0].BackgroundCause; got != want {
		t.Fatalf("saved cause %q, want %q", got, want)
	}
	if got := s.View().Watches[0].BackgroundCause; got != want {
		t.Fatalf("view cause %q, want %q", got, want)
	}
}

// Claude Desktop that comes back newer after a rescue said it closed had
// restarted for an update, and the card of that rescue says so too.
func TestTheCardFollowsTheUpdate(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-00000000000e"
	f, s, apps, clock := handDesktop(t, a)
	pass(s, clock, inDesktop(a))
	apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"})
	pass(s, clock)
	pass(s, clock)
	pass(s, clock, inBackground(a))
	apps.set(AppsNow{DesktopKnown: true, DesktopRunning: true, DesktopVersion: "2.2.0"})
	pass(s, clock, inBackground(a))
	want := "Claude Desktop restarted for an update from 2.1.0 to 2.2.0"
	st, err := f.d.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Watches[0].BackgroundCause; got != want {
		t.Fatalf("saved cause %q, want %q", got, want)
	}
}

// A session open in two apps at once that goes down in both is explained
// by the one its watch is in.
func TestTwoCopiesAreExplainedByTheWatchedOne(t *testing.T) {
	a := "aaaaaaaa-0000-4000-8000-00000000000f"
	f, s, _, clock := handDesktop(t, a)
	pass(s, clock, inDesktop(a), inBackground(a))
	pass(s, clock)
	pass(s, clock)
	if got := rescueReason(t, f); got != "the session ended while Claude Desktop kept running" {
		t.Fatalf("reason %q", got)
	}
}

// Claude Desktop pauses its idle sessions to free memory and keeps
// running. Babysat sessions that go down within moments of each other while
// it runs on are told as that pause, under one line, and their cards say
// so. One alone, two far apart, or two first seen gone just after the
// computer woke keep the plain line, and a Desktop that turns out to have
// closed is told as closed.
func TestSessionsDesktopPausesTogetherAreToldAsAPause(t *testing.T) {
	paused := "Claude Desktop paused several sessions at once, as it does to free memory"
	a := "aaaaaaaa-0000-4000-8000-000000000151"
	b := "bbbbbbbb-0000-4000-8000-000000000151"
	c := "cccccccc-0000-4000-8000-000000000151"
	// run drives one-second passes over the sessions, each going down at
	// its step in downAt, the first pass coming jump after the one before
	// it. closeAt, when not 0, is the step from which Desktop looks closed.
	// blipAt, when not 0, is a step at which b alone is missing for one look.
	blipAt := 0
	run := func(t *testing.T, downAt map[string]int, jump time.Duration, closeAt, steps int) (*fixture, *Supervisor) {
		var ids []string
		for _, id := range []string{a, b, c} {
			if _, ok := downAt[id]; ok {
				ids = append(ids, id)
			}
		}
		f, s, apps, clock := handDesktop(t, ids...)
		var up []claude.Session
		for _, id := range ids {
			up = append(up, inDesktop(id))
		}
		pass(s, clock, up...)
		for i := 1; i <= steps; i++ {
			d := time.Second
			if i == 1 {
				d = jump
			}
			*clock = clock.Add(d)
			if closeAt != 0 && i == closeAt {
				apps.set(AppsNow{DesktopKnown: true, DesktopVersion: "2.1.0"})
			}
			var running []claude.Session
			for _, id := range ids {
				switch {
				case countCalls(f, "--bg --resume "+id) > 0:
					running = append(running, inBackground(id))
				case id == b && i == blipAt:
				case i < downAt[id]:
					running = append(running, inDesktop(id))
				}
			}
			s.reconcileForTest(observe.Snapshot{At: *clock, Sessions: running})
		}
		return f, s
	}
	reasons := func(f *fixture) (rescues map[string]string, groups []string) {
		rescues = map[string]string{}
		for _, e := range activity(f) {
			if e.Automatic && strings.HasPrefix(e.Message, "resumed as background") {
				rescues[e.Session] = e.Reason
			}
			if strings.HasSuffix(e.Message, "babysat sessions went down.") {
				groups = append(groups, e.Message)
			}
		}
		return
	}
	all := func(t *testing.T, rescues map[string]string, n int, want string) {
		t.Helper()
		if len(rescues) != n {
			t.Fatalf("rescues %q, want %d", rescues, n)
		}
		for id, r := range rescues {
			if r != want {
				t.Fatalf("%s: %q, want %q", id, r, want)
			}
		}
	}

	t.Run("together", func(t *testing.T) {
		f, s := run(t, map[string]int{a: 1, b: 1, c: 1}, time.Second, 0, 20)
		rescues, groups := reasons(f)
		all(t, rescues, 3, paused)
		if len(groups) != 1 || groups[0] != paused+": 3 babysat sessions went down." {
			t.Fatalf("groups %q", groups)
		}
		for _, w := range s.View().Watches {
			if w.BackgroundCause != paused {
				t.Fatalf("card of %s says %q", w.ShortID, w.BackgroundCause)
			}
		}
	})
	t.Run("moments apart", func(t *testing.T) {
		f, _ := run(t, map[string]int{a: 1, b: 4}, time.Second, 0, 25)
		rescues, groups := reasons(f)
		all(t, rescues, 2, paused)
		if len(groups) != 1 {
			t.Fatalf("groups %q", groups)
		}
	})
	t.Run("beside one missing for a look", func(t *testing.T) {
		blipAt = 1
		defer func() { blipAt = 0 }()
		f, _ := run(t, map[string]int{a: 1, b: 1000}, time.Second, 0, 20)
		rescues, groups := reasons(f)
		all(t, rescues, 1, desktopKeptRunning)
		if len(groups) != 0 {
			t.Fatalf("groups %q", groups)
		}
	})
	t.Run("alone", func(t *testing.T) {
		f, _ := run(t, map[string]int{a: 1}, time.Second, 0, 20)
		rescues, groups := reasons(f)
		all(t, rescues, 1, desktopKeptRunning)
		if len(groups) != 0 {
			t.Fatalf("groups %q", groups)
		}
	})
	t.Run("far apart", func(t *testing.T) {
		f, _ := run(t, map[string]int{a: 1, b: 40}, time.Second, 0, 60)
		rescues, groups := reasons(f)
		all(t, rescues, 2, desktopKeptRunning)
		if len(groups) != 0 {
			t.Fatalf("groups %q", groups)
		}
	})
	t.Run("seen after a sleep", func(t *testing.T) {
		f, _ := run(t, map[string]int{a: 1, b: 1}, 5*time.Minute, 0, 100)
		rescues, groups := reasons(f)
		all(t, rescues, 2, desktopKeptRunning)
		if len(groups) != 0 {
			t.Fatalf("groups %q", groups)
		}
	})
	t.Run("then Desktop closed", func(t *testing.T) {
		f, _ := run(t, map[string]int{a: 1, b: 1}, time.Second, 4, 20)
		rescues, _ := reasons(f)
		all(t, rescues, 2, desktopClosed)
	})
}
