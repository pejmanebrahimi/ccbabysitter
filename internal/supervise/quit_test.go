package supervise

import (
	"strings"
	"testing"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/observe"
	"ccbabysitter.dev/ccbabysitter/internal/state"
)

// A babysat terminal session quit on purpose, with /exit or Ctrl+C twice,
// has its session file removed and leaves the shell that started it
// running: its babysitting ends, Activity says why, and it is not started
// again. A closed window or a dropped SSH connection ends the shell too, a
// crash or a kill leaves the file, and a session started by something other
// than a shell cannot be told apart: all of those are brought back.
func TestASessionQuitInItsTerminalIsLetGo(t *testing.T) {
	const pid, shell = 4100, 4000
	for _, c := range []struct {
		name      string
		shellExe  string
		shellDies bool
		fileLeft  bool
		reused    bool // the shell's pid now names another process
		noFileFn  bool
		younger   bool // the shell started after the session's process
		promise   string
		origin    claude.Host
		// closeSlow is a shell that outlives the session for 3 seconds, as
		// one in a Windows console being closed can.
		closeSlow bool
		wantQuit  bool
	}{
		{name: "quit", shellExe: "/bin/bash", wantQuit: true},
		{name: "quit from zsh", shellExe: "/usr/bin/zsh", wantQuit: true},
		{name: "quit from PowerShell", shellExe: `C:\Program Files\PowerShell\7\pwsh.exe`, wantQuit: true},
		{name: "window closed", shellExe: "/bin/bash", shellDies: true},
		{name: "crash or kill", shellExe: "/bin/bash", fileLeft: true},
		{name: "not started by a shell", shellExe: "/usr/sbin/sshd"},
		{name: "shell pid reused", shellExe: "/bin/bash", reused: true},
		{name: "file not looked for", shellExe: "/bin/bash", noFileFn: true},
		{name: "parent younger than the session", shellExe: "/bin/bash", younger: true},
		{name: "from VS Code", shellExe: "/bin/bash", origin: claude.HostVSCode},
		{name: "console closing slowly", shellExe: `C:\Windows\System32\cmd.exe`, closeSlow: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			id := "dddddddd-0000-4000-8000-000000000006"
			f := newFixture(t, nil)
			f.r.SetRespond(resumeWithRC(f))
			clock := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
			f.d.Now = func() time.Time { return clock }
			f.p.SetAlive(pid, true)
			f.p.SetParent(pid, shell)
			f.p.SetAlive(shell, true)
			f.p.SetCreateTime(shell, 1000)
			f.p.SetExe(shell, c.shellExe)
			f.p.SetCreateTime(pid, 1500)
			if c.younger {
				f.p.SetCreateTime(pid, 900)
			}
			f.d.SessionFileLeft = func(int) bool { return c.fileLeft }
			if c.noFileFn {
				f.d.SessionFileLeft = nil
			}
			s := New(*f.d)
			f.writeTranscript(t, "/home/dev/ws", id)
			promise, origin := "inplace", claude.HostTerminal
			if c.promise != "" {
				promise = c.promise
			}
			if c.origin != "" {
				origin = c.origin
			}
			s.addWatchForTest(state.Watch{SessionID: id, ShortID: id[:8], Name: "notes", Cwd: "/home/dev/ws",
				OriginHost: origin, PromiseState: promise, HasSavedOptions: true})
			step := 5 * time.Second
			run := func(sessions ...claude.Session) {
				clock = clock.Add(step)
				s.reconcileForTest(observe.Snapshot{At: clock, Sessions: sessions})
			}
			run(claude.Session{ID: id, PID: pid, Host: claude.HostTerminal})
			f.p.SetAlive(pid, false)
			if c.shellDies {
				f.p.SetAlive(shell, false)
			}
			if c.reused {
				f.p.SetCreateTime(shell, 2000)
			}
			if c.closeSlow {
				// Two looks a moment apart find the session gone and the
				// shell still running; the shell ends 3 seconds later.
				step = 300 * time.Millisecond
				run()
				run()
				if countCalls(f, "--bg --resume "+id) > 0 || s.find(id) == nil {
					t.Fatalf("judged before the shell had time to end: %v", activity(f))
				}
				step = time.Second
				run()
				run()
				f.p.SetAlive(shell, false)
			}
			for i := 0; i < 6; i++ {
				run()
			}
			resumed := countCalls(f, "--bg --resume "+id) > 0
			quitLine := false
			for _, e := range activity(f) {
				if e.Reason == QuitReason && e.Automatic && strings.Contains(e.Message, "was quit in its terminal, so it is no longer babysat and was not started again.") {
					quitLine = true
				}
			}
			if c.wantQuit && (resumed || !quitLine || s.find(id) != nil) {
				t.Fatalf("resumed %v, line %v, still babysat %v: %v", resumed, quitLine, s.find(id) != nil, activity(f))
			}
			if !c.wantQuit && (!resumed || quitLine) {
				t.Fatalf("resumed %v, line %v: %v", resumed, quitLine, activity(f))
			}
		})
	}
}

func TestIsShell(t *testing.T) {
	for exe, want := range map[string]bool{
		"/bin/bash": true, "/usr/local/bin/fish": true, "zsh": true, "/bin/sh": true,
		`C:\Windows\System32\cmd.exe`: true, `C:\Program Files\PowerShell\7\pwsh.exe`: true,
		`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`: true,
		"/usr/bin/tmux": false, "/usr/sbin/sshd": false, "/Applications/iTerm.app/Contents/MacOS/iTerm2": false,
		`C:\Program Files\WindowsApps\Microsoft.WindowsTerminal\WindowsTerminal.exe`: false, "": false,
	} {
		if got := isShell(exe); got != want {
			t.Errorf("isShell(%q) = %v, want %v", exe, got, want)
		}
	}
}

// The files a crash leaves can be cleared away moments later, by another
// Claude Code that starts, or by the CLI when it is asked for its list,
// which a rescue does. What the first look after the crash saw is kept.
func TestACrashWhoseFilesAreClearedAwayIsStillACrash(t *testing.T) {
	const pid, shell = 4100, 4000
	id := "dddddddd-0000-4000-8000-000000000026"
	f := newFixture(t, nil)
	left := true
	resume := resumeWithRC(f)
	f.r.SetRespond(func(args []string) (string, error) {
		if len(args) > 0 && args[0] == "agents" {
			left = false
		}
		return resume(args)
	})
	clock := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	f.d.Now = func() time.Time { return clock }
	f.p.SetAlive(pid, true)
	f.p.SetParent(pid, shell)
	f.p.SetAlive(shell, true)
	f.p.SetCreateTime(shell, 1000)
	f.p.SetCreateTime(pid, 1500)
	f.p.SetExe(shell, "/bin/bash")
	f.d.SessionFileLeft = func(int) bool { return left }
	s := New(*f.d)
	f.writeTranscript(t, "/home/dev/ws", id)
	s.addWatchForTest(state.Watch{SessionID: id, ShortID: id[:8], Cwd: "/home/dev/ws",
		OriginHost: claude.HostTerminal, PromiseState: "inplace", HasSavedOptions: true})
	run := func(sessions ...claude.Session) {
		clock = clock.Add(5 * time.Second)
		s.reconcileForTest(observe.Snapshot{At: clock, Sessions: sessions})
	}
	run(claude.Session{ID: id, PID: pid, Host: claude.HostTerminal})
	f.p.SetAlive(pid, false)
	for i := 0; i < 6; i++ {
		run()
	}
	if countCalls(f, "--bg --resume "+id) == 0 || s.find(id) == nil {
		t.Fatalf("not brought back: %v", activity(f))
	}
}

// Another Claude Code session that starts right after a crash can clear the
// files away before the first look. It started between the last look that
// saw the session and the first that missed it, so nothing tells a quit,
// and the session is brought back. One started after a quit was seen is no
// such sign: people quit one session and start the next.
func TestAnotherSessionStartingAroundTheEnd(t *testing.T) {
	const pid, shell = 4100, 4000
	for _, c := range []struct {
		name    string
		started time.Duration // after the last look that saw the session
		back    bool
	}{
		{"its process started then, its session later", 20 * time.Second, true},
		{"started before the first look that missed it", 2 * time.Second, true},
		{"started after the quit was seen", 9 * time.Second, false},
		{"ran all along", -time.Hour, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			id := "dddddddd-0000-4000-8000-000000000028"
			f := newFixture(t, nil)
			f.r.SetRespond(resumeWithRC(f))
			clock := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
			f.d.Now = func() time.Time { return clock }
			f.p.SetAlive(pid, true)
			f.p.SetParent(pid, shell)
			f.p.SetAlive(shell, true)
			f.p.SetCreateTime(shell, 1000)
			f.p.SetCreateTime(pid, 1500)
			f.p.SetExe(shell, "/bin/bash")
			f.d.SessionFileLeft = func(int) bool { return false }
			s := New(*f.d)
			f.writeTranscript(t, "/home/dev/ws", id)
			s.addWatchForTest(state.Watch{SessionID: id, ShortID: id[:8], Cwd: "/home/dev/ws",
				OriginHost: claude.HostTerminal, PromiseState: "inplace", HasSavedOptions: true})
			run := func(sessions ...claude.Session) {
				clock = clock.Add(5 * time.Second)
				s.reconcileForTest(observe.Snapshot{At: clock, Sessions: sessions})
			}
			run(claude.Session{ID: id, PID: pid, Host: claude.HostTerminal})
			other := claude.Session{ID: "eeeeeeee-0000-4000-8000-000000000028", PID: 6100, Host: claude.HostTerminal, StartedAt: clock.Add(c.started)}
			ahead := c.back && c.started > 5*time.Second
			if ahead {
				f.p.SetAlive(6100, true)
				f.p.SetCreateTime(6100, clock.Add(2*time.Second).UnixMilli())
			}
			f.p.SetAlive(pid, false)
			for i := 0; i < 6; i++ {
				if !ahead && clock.Add(5*time.Second).Before(other.StartedAt) {
					run()
					continue
				}
				run(other)
			}
			if back := countCalls(f, "--bg --resume "+id) > 0; back != c.back {
				t.Fatalf("brought back %v, want %v: %v", back, c.back, activity(f))
			}
		})
	}
}

// A quit takes a moment: its files can still be there while its process
// ends, and that is not held against it.
func TestAQuitCaughtWhileItEndsIsStillAQuit(t *testing.T) {
	const pid, shell = 4100, 4000
	id := "dddddddd-0000-4000-8000-000000000027"
	f := newFixture(t, nil)
	f.r.SetRespond(resumeWithRC(f))
	clock := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	f.d.Now = func() time.Time { return clock }
	f.p.SetAlive(pid, true)
	f.p.SetParent(pid, shell)
	f.p.SetAlive(shell, true)
	f.p.SetCreateTime(shell, 1000)
	f.p.SetCreateTime(pid, 1500)
	f.p.SetExe(shell, "/bin/bash")
	left := true
	f.d.SessionFileLeft = func(int) bool { return left }
	s := New(*f.d)
	f.writeTranscript(t, "/home/dev/ws", id)
	s.addWatchForTest(state.Watch{SessionID: id, ShortID: id[:8], Cwd: "/home/dev/ws",
		OriginHost: claude.HostTerminal, PromiseState: "inplace", HasSavedOptions: true})
	run := func(sessions ...claude.Session) {
		clock = clock.Add(5 * time.Second)
		s.reconcileForTest(observe.Snapshot{At: clock, Sessions: sessions})
	}
	run(claude.Session{ID: id, PID: pid, Host: claude.HostTerminal})
	run()
	f.p.SetAlive(pid, false)
	left = false
	for i := 0; i < 6; i++ {
		run()
	}
	if countCalls(f, "--bg --resume "+id) > 0 || s.find(id) != nil {
		t.Fatalf("brought back: %v", activity(f))
	}
}

// A session open in a terminal and in VS Code at once that is quit in the
// terminal runs on in VS Code. When VS Code then loses it, the old
// terminal process, whose file is gone and whose shell still runs, says
// nothing: the session is brought back.
func TestAQuitInOneAppIsNotHeldAgainstAnother(t *testing.T) {
	const pid, shell = 4100, 4000
	id := "dddddddd-0000-4000-8000-000000000016"
	f := newFixture(t, nil)
	f.r.SetRespond(resumeWithRC(f))
	clock := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	f.d.Now = func() time.Time { return clock }
	f.p.SetAlive(pid, true)
	f.p.SetParent(pid, shell)
	f.p.SetAlive(shell, true)
	f.p.SetCreateTime(shell, 1000)
	f.p.SetExe(shell, "/bin/bash")
	f.d.SessionFileLeft = func(int) bool { return false }
	s := New(*f.d)
	f.writeTranscript(t, "/home/dev/ws", id)
	s.addWatchForTest(state.Watch{SessionID: id, ShortID: id[:8], Cwd: "/home/dev/ws",
		OriginHost: claude.HostTerminal, PromiseState: "inplace", HasSavedOptions: true})
	run := func(sessions ...claude.Session) {
		clock = clock.Add(5 * time.Second)
		s.reconcileForTest(observe.Snapshot{At: clock, Sessions: sessions})
	}
	vscode := claude.Session{ID: id, PID: 5100, Host: claude.HostVSCode}
	run(claude.Session{ID: id, PID: pid, Host: claude.HostTerminal}, vscode)
	f.p.SetAlive(pid, false)
	run(vscode)
	run(vscode)
	for i := 0; i < 6; i++ {
		run()
	}
	if countCalls(f, "--bg --resume "+id) == 0 || s.find(id) == nil {
		t.Fatalf("not brought back: %v", activity(f))
	}
	for _, e := range activity(f) {
		if e.Reason == QuitReason {
			t.Fatalf("told as a quit: %v", activity(f))
		}
	}
}
