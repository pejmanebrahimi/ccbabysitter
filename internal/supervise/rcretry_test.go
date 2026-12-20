package supervise

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/observe"
	"ccbabysitter.dev/ccbabysitter/internal/state"
)

// rcFixture is a babysat session carried by a background copy that was
// started asking for Remote Control, on a clock the test moves.
type rcFixture struct {
	f    *fixture
	s    *Supervisor
	id   string
	base time.Time
	mu   sync.Mutex
	now  time.Time
	busy bool
}

func newRCFixture(t *testing.T) *rcFixture {
	t.Helper()
	r := &rcFixture{id: "2c2c2c2c-0000-4000-8000-000000000001", base: time.Now()}
	r.now = r.base
	r.f = newFixture(t, func([]string) (string, error) { return "restarted 2c2c2c2c", nil })
	r.f.d.Now = func() time.Time {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.now
	}
	r.s = New(*r.f.d)
	r.s.addWatchForTest(state.Watch{SessionID: r.id, ShortID: "2c2c2c2c", Name: "far-away", Cwd: "/home/dev/ws",
		OriginHost: claude.HostDesktop, OriginRemoteControl: true, PromiseState: "fallback", HasSavedOptions: true})
	r.s.waitForRC(r.id)
	return r
}

// at moves the clock to after past base and runs the Remote Control check
// with the background copy running, with Remote Control or without.
// The clock moves in steps of a few seconds, with a pass at each, as it
// does while the computer is awake: a jump of minutes would be taken for
// a sleep.
func (r *rcFixture) at(after time.Duration, rc bool) { r.run(after, rc, true) }

// gone is at, with the background copy not running.
func (r *rcFixture) gone(after time.Duration) { r.run(after, false, false) }

func (r *rcFixture) run(after time.Duration, rc, running bool) {
	r.mu.Lock()
	from := r.now.Sub(r.base)
	r.mu.Unlock()
	for t := from + 5*time.Second; ; t += 5 * time.Second {
		if t > after {
			t = after
		}
		r.mu.Lock()
		r.now = r.base.Add(t)
		r.mu.Unlock()
		snap := observe.Snapshot{At: r.base.Add(t)}
		if running {
			snap.Sessions = []claude.Session{{
				ID: r.id, ShortID: "2c2c2c2c", PID: 9, Host: claude.HostBackground, Cwd: "/home/dev/ws", RemoteControl: rc,
			}}
			if r.busy {
				snap.Sessions[0].Status = "busy"
			}
		}
		// A whole pass, so the view reads the same snapshot.
		r.s.reconcileForTest(snap)
		if t >= after {
			return
		}
	}
}

func (r *rcFixture) respawns() int { return countCalls(r.f, "respawn 2c2c2c2c") }

func (r *rcFixture) said(sub string) int {
	n := 0
	for _, e := range r.f.d.Log.Recent(50, "") {
		if strings.Contains(e.Message, sub) {
			n++
		}
	}
	return n
}

// A background copy CC Babysitter started asking for Remote Control that
// still has none after a while is restarted once, so it asks again, and
// Activity says so. If it still has none after the restart, Activity says
// that too, with what to do, and the card says it; once Remote Control
// comes on, the card stops saying it.
func TestRemoteControlThatDoesNotComeUpIsTriedOnceMore(t *testing.T) {
	r := newRCFixture(t)
	r.at(time.Minute, false)
	if n := r.respawns(); n != 0 {
		t.Fatalf("restarted before the wait was over: %v", r.f.r.CallList())
	}
	r.at(rcRetryAfter+time.Second, false)
	r.at(rcRetryAfter+2*time.Second, false)
	if n := r.respawns(); n != 1 {
		t.Fatalf("want one restart, got %d: %v", n, r.f.r.CallList())
	}
	if r.said("restarted background copy 2c2c2c2c once, so it asks for Remote Control again") != 1 {
		t.Fatalf("Activity does not say the copy was restarted: %v", r.f.d.Log.Recent(20, ""))
	}
	r.at(2*rcRetryAfter+3*time.Second, false)
	r.at(3*rcRetryAfter, false)
	if n := r.respawns(); n != 1 {
		t.Fatalf("restarted more than once: %v", r.f.r.CallList())
	}
	if r.said("Remote Control is still off after the restart") != 1 {
		t.Fatalf("Activity does not say once that it stayed off: %v", r.f.d.Log.Recent(20, ""))
	}
	w := r.s.View().Watches[0]
	if !w.RCGaveUp || !strings.Contains(w.RCHint, "did not come up") {
		t.Fatalf("the card does not say Remote Control did not come up: %+v", w)
	}
	r.at(3*rcRetryAfter+time.Second, true)
	if w := r.s.View().Watches[0]; w.RCGaveUp {
		t.Fatalf("the card still says it once Remote Control is on: %+v", w)
	}
}

// When Remote Control comes up on its own within the wait, nothing is
// restarted and Activity says nothing more.
func TestRemoteControlThatComesUpIsLeftAlone(t *testing.T) {
	r := newRCFixture(t)
	r.at(time.Minute, true)
	r.at(rcRetryAfter+time.Second, true)
	if n := r.respawns(); n != 0 {
		t.Fatalf("restarted a copy that has Remote Control: %v", r.f.r.CallList())
	}
	if r.said("Remote Control") != 0 {
		t.Fatalf("Activity says something: %v", r.f.d.Log.Recent(20, ""))
	}
}

// A resume that asked for Remote Control and did not see it connect in its
// wait says so in its result, so the supervisor waits for it.
func TestAResumeWithoutRemoteControlYetSaysSo(t *testing.T) {
	f := newFixture(t, func(args []string) (string, error) {
		if strings.HasPrefix(strings.Join(args, " "), "--bg --resume") {
			return "backgrounded \u00b7 3d3d3d3d \u00b7 far", nil
		}
		return "", nil
	})
	_, res := f.d.resumeBackground(context.Background(), "3d3d3d3d-0000-4000-8000-000000000001", "far", "/home/dev/ws", false)
	if !res.OK || !res.RCPending {
		t.Fatalf("want an OK result waiting for Remote Control: %+v", res)
	}
}

// A rescue whose copy has no Remote Control yet is waited for only when
// the session had Remote Control before: one that never had it is not
// restarted to get it.
func TestOnlyASessionThatHadRemoteControlIsWaitedFor(t *testing.T) {
	for _, had := range []bool{true, false} {
		id := "4e4e4e4e-0000-4000-8000-000000000001"
		f := newFixture(t, func(args []string) (string, error) {
			a := strings.Join(args, " ")
			switch {
			case a == "agents --json":
				return "[]", nil
			case strings.HasPrefix(a, "--bg --resume"):
				return "backgrounded \u00b7 4e4e4e4e \u00b7 far", nil
			}
			return "", nil
		})
		f.writeTranscript(t, "/home/dev/ws", id)
		s := New(*f.d)
		s.addWatchForTest(state.Watch{SessionID: id, ShortID: "4e4e4e4e", Cwd: "/home/dev/ws",
			OriginHost: claude.HostTerminal, OriginRemoteControl: had, PromiseState: "inplace"})
		at := time.Now()
		for i := 1; i <= 5 && countCalls(f, "--bg --resume ") == 0; i++ {
			s.reconcileForTest(observe.Snapshot{At: at.Add(time.Duration(i) * time.Second)})
		}
		if countCalls(f, "--bg --resume ") != 1 {
			t.Fatalf("had=%v: not resumed: %v", had, f.r.CallList())
		}
		waiting := false
		s.ask(func(context.Context) Result {
			_, waiting = s.rcWaits[id]
			return Result{OK: true}
		})
		if waiting != had {
			t.Fatalf("had Remote Control %v, waited for it %v", had, waiting)
		}
	}
}

// claude respawn ends the old process before the new one has written its
// session file. The copy being gone for a moment after the restart is not
// a rescue, and the wait carries on, so giving up still happens.
func TestTheMomentARestartedCopyIsGoneIsNotARescue(t *testing.T) {
	r := newRCFixture(t)
	r.at(rcRetryAfter+time.Second, false)
	if r.respawns() != 1 {
		t.Fatalf("not restarted: %v", r.f.r.CallList())
	}
	r.gone(rcRetryAfter + 30*time.Second)
	if n := countCalls(r.f, "--bg --resume "); n != 0 {
		t.Fatalf("resumed beside the restarted copy: %v", r.f.r.CallList())
	}
	r.at(2*rcRetryAfter+5*time.Second, false)
	if r.said("Remote Control is still off after the restart") != 1 {
		t.Fatalf("the wait was dropped in the gap: %v", r.f.d.Log.Recent(20, ""))
	}
}

// A stuck watch is never restarted on its own. Remote Control is given up
// on without a restart, and nothing says a restart happened.
func TestAStuckWatchIsNotRestartedForRemoteControl(t *testing.T) {
	r := newRCFixture(t)
	r.s.ask(func(context.Context) Result {
		r.s.find(r.id).Paused = true
		return Result{OK: true}
	})
	r.at(rcRetryAfter+time.Second, false)
	if r.respawns() != 0 {
		t.Fatalf("a stuck watch was restarted: %v", r.f.r.CallList())
	}
	if r.said("after the restart") != 0 || r.said("Remote Control is still off.") != 1 {
		t.Fatalf("Activity does not say plainly that it is still off: %v", r.f.d.Log.Recent(20, ""))
	}
}

// A restart that fails says so, and the card does not claim a restart.
func TestARestartThatFailsIsNotCalledARestart(t *testing.T) {
	r := newRCFixture(t)
	r.f.r.SetRespond(func([]string) (string, error) { return "no such session", errors.New("exit status 1") })
	r.at(rcRetryAfter+time.Second, false)
	if r.said("could not restart background copy 2c2c2c2c") != 1 || r.said("after the restart") != 0 {
		t.Fatalf("Activity does not say the restart failed: %v", r.f.d.Log.Recent(20, ""))
	}
	w := r.s.View().Watches[0]
	if !w.RCGaveUp || strings.Contains(w.RCHint, "restart") {
		t.Fatalf("the card claims a restart: %+v", w.RCHint)
	}
}

// A copy that is working is not restarted: the restart waits until it is
// idle.
func TestABusyCopyIsNotRestartedForRemoteControl(t *testing.T) {
	r := newRCFixture(t)
	r.busy = true
	r.at(rcRetryAfter+30*time.Second, false)
	if r.respawns() != 0 {
		t.Fatalf("a busy copy was restarted: %v", r.f.r.CallList())
	}
	r.busy = false
	r.at(rcRetryAfter+40*time.Second, false)
	if r.respawns() != 1 {
		t.Fatalf("not restarted once idle: %v", r.f.r.CallList())
	}
}
