package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/client"
	"ccbabysitter.dev/ccbabysitter/internal/hosts"
	"ccbabysitter.dev/ccbabysitter/internal/procs"
	"ccbabysitter.dev/ccbabysitter/internal/state"
	"ccbabysitter.dev/ccbabysitter/internal/supervise"
)

// The end-to-end test with a real Claude Code. It starts real sessions and
// costs a few tokens, so it runs only when CCB_E2E=1 is set, on a machine
// meant for it: Claude Code installed and logged in, and CCB_E2E_DIR naming
// a folder Claude Code trusts. Everywhere else it skips, so go test ./...
// never touches a real session.
//
// It runs the real serve path in this process with a temporary state
// folder, on a random port, and drives it with the control commands, as a
// person or an agent would. It only stops sessions it started itself, with
// claude stop, and at the end stops them and removes their background jobs.
// Their conversations stay in Claude Code's own files, two for each run.
//
// To run it on another machine without Go, build it there or cross-compile:
//
//	go test -c -o ccbabysitter.test ./cmd/ccbabysitter
//	CCB_E2E=1 CCB_E2E_DIR=/path/to/trusted/folder ./ccbabysitter.test -test.run TestRealClaude -test.v
func TestRealClaude(t *testing.T) {
	if os.Getenv("CCB_E2E") != "1" {
		t.Skip("set CCB_E2E=1 to run the end-to-end test with a real Claude Code")
	}
	dir := os.Getenv("CCB_E2E_DIR")
	if dir == "" || !filepath.IsAbs(dir) {
		t.Fatal("CCB_E2E_DIR must name a folder, as an absolute path, that Claude Code trusts")
	}
	cli := claude.FindCLI()
	if cli == "" {
		t.Fatal("the claude CLI was not found")
	}
	// A copy that already runs on this machine would see the test's
	// sessions too, and could act on them. The real process check makes a
	// lock left by a copy that has gone count as free.
	state.UseRealProcessChecks(procs.NewReal().Exists)
	if state.IsHeld(state.DefaultDir()) {
		t.Fatal("CC Babysitter is already running on this machine; quit it first")
	}

	r := &realRun{t: t, cli: cli, dir: dir}
	r.startServe()
	// On a machine with no display, a new background session is babysat on
	// its own. The test babysits each one itself, so that the babysit
	// command is what is tested.
	r.must(0, "settings", "auto-babysit", "off")

	t.Run("a babysat session comes back after Claude Code stops it", func(t *testing.T) {
		r.t = t
		id := r.newBackgroundSession()
		s := r.waitFor(id, "running in the background, not babysat", 2*time.Minute, func(s client.Session) bool {
			return s.Running && s.App == "background" && !s.Babysat
		})
		if out := r.must(0, "babysit", id); !strings.Contains(out, "Babysitting") {
			t.Fatalf("babysit did not start babysitting: %s", out)
		}
		before := len(r.automatic(id))
		oldPID := s.PID
		r.claude("stop", s.ShortID)
		// A new process, so the copy that was stopped, still listed for a
		// moment, is not taken for the one that came back.
		r.waitFor(id, "back in the background, babysat, with Remote Control", rescueWait, func(s client.Session) bool {
			return s.Running && s.App == "background" && s.Babysat && s.RemoteControl && s.PID != oldPID
		})
		auto := r.automatic(id)
		if len(auto) <= before {
			t.Fatalf("Activity has no automatic entry for %s after the rescue", s.ShortID)
		}
		if e := auto[0]; e.Reason == "" || !strings.Contains(e.Message, "resumed") {
			t.Fatalf("the rescue's Activity entry does not say what was done and why: %+v", e)
		}
	})

	t.Run("a session that is not babysat stays down", func(t *testing.T) {
		r.t = t
		id := r.newBackgroundSession()
		s := r.waitFor(id, "running in the background, not babysat", 2*time.Minute, func(s client.Session) bool {
			return s.Running && s.App == "background" && !s.Babysat
		})
		// Babysat and then not, as a person would do it, so the session is
		// known to the copy and its letting go is on record.
		r.must(0, "babysit", id)
		r.must(0, "unbabysit", id)
		r.waitOutGrace()
		before := len(r.automatic(id))
		r.claude("stop", s.ShortID)
		r.waitFor(id, "not running", time.Minute, func(s client.Session) bool { return !s.Running })
		// As long as a rescue is given in the first subtest, looking all
		// the while, so a wrongful resume that is slow is still caught.
		deadline := time.Now().Add(rescueWait)
		for time.Now().Before(deadline) {
			if got := r.session(id); got.Running {
				t.Fatalf("a session that is not babysat was started again: %+v", got)
			}
			if n := len(r.automatic(id)); n != before {
				t.Fatalf("Activity has %d new automatic entries for a session that is not babysat", n-before)
			}
			time.Sleep(5 * time.Second)
		}
	})
}

// realRun is one run of the serve path against the real Claude Code.
type realRun struct {
	t   *testing.T
	cli string
	dir string
	url string
	env controlEnv
	// started is when serve was started, for waitOutGrace.
	started time.Time
}

// rescueWait is how long a babysat session is given to come back, and how
// long a session that is not babysat is watched for coming back wrongly.
const rescueWait = 2 * time.Minute

// startupGrace is how long after start the supervisor leaves sessions to
// the apps that restore their own, on a machine with a display: the
// default of supervise.Deps.StartupGrace. A machine with no display has
// none.
const startupGrace = 90 * time.Second

// waitOutGrace waits until the supervisor's startup grace is over, so a
// check that nothing was started again is not passed only because nothing
// could be yet.
func (r *realRun) waitOutGrace() {
	if hosts.Headless() {
		return
	}
	if left := time.Until(r.started.Add(startupGrace + 5*time.Second)); left > 0 {
		r.t.Logf("waiting %s for the startup grace to end", left.Round(time.Second))
		time.Sleep(left)
	}
}

// startServe runs serve until the test ends, with its own state folder.
func (r *realRun) startServe() {
	t := r.t
	stateDir, err := os.MkdirTemp("", "ccbabysitter-e2e-*")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncWriter{}
	r.started = time.Now()
	done := make(chan int, 1)
	go func() {
		done <- serve(ctx, serveOptions{NoOpen: true, Port: 0, stateDir: stateDir}, out)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("serve did not stop")
		}
		// The log can still be open on Windows for a moment; a folder
		// left in the temporary folder is harmless.
		_ = os.RemoveAll(stateDir)
	})
	// The token a banner prints opens the page once. Without it, each
	// command reads the key from the state folder.
	r.url = withoutToken(waitForBanner(t, out, done))
	r.env = controlEnv{stateDir: stateDir, self: func(supervise.View) (int, bool) { return 0, false }}
}

// waitForBanner waits for the page address in serve's banner, which comes
// after a first look at the session files and at the claude CLI, a look
// that may take as long as 20 seconds on its own. It fails at once when
// serve ends first, with what it printed.
func waitForBanner(t *testing.T, out *syncWriter, done <-chan int) string {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if m := pageURLRe.FindStringSubmatch(out.String()); m != nil {
			return m[1]
		}
		select {
		case code := <-done:
			t.Fatalf("serve ended with %d before it printed the page address:\n%s", code, out.String())
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatalf("serve printed no page address in 90 seconds:\n%s", out.String())
	return ""
}

// newBackgroundSession makes a short conversation in r.dir and continues it
// as a background session with Remote Control, as a person would before
// babysitting it. A conversation must have something in it to be resumed.
// It is stopped and removed when the test ends.
func (r *realRun) newBackgroundSession() string {
	t := r.t
	id := newUUID(t)
	// Registered first, so a background job that started before a step
	// failed is still stopped.
	t.Cleanup(func() { r.cleanUp(t, id) })
	r.claude("-p", "Reply with the single word ok.", "--session-id", id, "--model", "haiku")
	r.claude("--bg", "--resume", id, "--remote-control")
	return id
}

// cleanUp stops the session with the full id and removes its background
// job. Its short id is read again, since the copy running now can be a
// later job than the first.
func (r *realRun) cleanUp(t *testing.T, id string) {
	s := r.session(id)
	short := s.ShortID
	if short == "" {
		short = id[:8]
	}
	if s.Babysat {
		// Not babysat first, or stopping it would start a rescue.
		if code, stdout, stderr := runCmd(t, r.env, "unbabysit", id, "--url", r.url); code != 0 {
			t.Errorf("cleanup: unbabysit %s = %d, so it is left running\n%s%s", short, code, stdout, stderr)
			return
		}
	}
	// Stopped even when it is not listed as running, since a step that
	// failed may have started it before the copy saw it. Stopping a
	// session that is not running only fails.
	if err := r.run("stop", short); err != nil && s.Running {
		t.Errorf("cleanup: claude stop %s: %v", short, err)
	}
	if err := r.run("rm", short); err != nil {
		t.Logf("cleanup: claude rm %s: %v", short, err)
	}
}

// claude runs the claude CLI in r.dir and fails the test when it fails.
func (r *realRun) claude(args ...string) {
	r.t.Helper()
	if err := r.run(args...); err != nil {
		r.t.Fatalf("claude %s: %v", strings.Join(args, " "), err)
	}
}

func (r *realRun) run(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.cli, args...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	return nil
}

// must runs a control command against the test's copy and checks its exit
// code.
func (r *realRun) must(want int, args ...string) string {
	r.t.Helper()
	code, stdout, stderr := runCmd(r.t, r.env, append(args, "--url", r.url)...)
	if code != want {
		r.t.Fatalf("%v = %d, want %d\nstdout: %s\nstderr: %s", args, code, want, stdout, stderr)
	}
	return stdout
}

// session is the session with the full id, as list --json gives it, or a
// zero Session when it is not listed.
func (r *realRun) session(id string) client.Session {
	r.t.Helper()
	var doc struct {
		Sessions []client.Session `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(r.must(0, "list", "--json")), &doc); err != nil {
		r.t.Fatal(err)
	}
	for _, s := range doc.Sessions {
		if s.ID == id {
			return s
		}
	}
	return client.Session{}
}

// waitFor waits until the session with the full id is listed in the state
// ok accepts, and returns it.
func (r *realRun) waitFor(id, what string, limit time.Duration, ok func(client.Session) bool) client.Session {
	r.t.Helper()
	deadline := time.Now().Add(limit)
	var s client.Session
	for time.Now().Before(deadline) {
		if s = r.session(id); s.ID != "" && ok(s) {
			return s
		}
		time.Sleep(2 * time.Second)
	}
	r.t.Fatalf("session %s was not %s within %s; last seen: %+v\nactivity:\n%s", id[:8], what, limit, s, r.must(0, "activity", "-n", "20"))
	return s
}

// automatic is the automatic Activity entries about the session, newest
// first.
func (r *realRun) automatic(short string) []activityEntry {
	r.t.Helper()
	var doc activityDoc
	if err := json.Unmarshal([]byte(r.must(0, "activity", short, "-n", "500", "--json")), &doc); err != nil {
		r.t.Fatal(err)
	}
	var out []activityEntry
	for _, e := range doc.Entries {
		if e.Automatic {
			out = append(out, e)
		}
	}
	return out
}

// newUUID is a random version 4 UUID, the form Claude Code takes as a
// session id.
func newUUID(t *testing.T) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
