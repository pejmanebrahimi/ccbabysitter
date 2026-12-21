package supervise

import (
	"path/filepath"
	"strings"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/observe"
)

// termProc is what is known of a babysat session's process in a terminal:
// its pid, and the shell that started it, by pid and creation time, or no
// shell when its parent is not one. looked is set once the parent could be
// read, so a parent that could not be read is asked for again.
type termProc struct {
	pid      int
	shell    int
	shellMs  int64
	hasShell bool
	looked   bool
	// procStart is the process's start as its session file recorded it, and
	// crashed is set once the process was seen ended with its session file
	// left. That file can be cleared away moments later, so it is kept.
	procStart string
	crashed   bool
}

// quitSettle is how long a session must have been gone, with its file
// removed and its shell still running, before that counts as a quit.
// Closing a console window on Windows gives every program in it a few
// seconds to end, so the shell can outlive the session for that long; on
// Linux and macOS it ends at once.
const quitSettle = 10 * time.Second

// shells are the programs, by file name in lower case without .exe, whose
// child a terminal session counts as when it was typed at a prompt.
var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true, "ksh": true, "mksh": true,
	"tcsh": true, "csh": true, "nu": true, "elvish": true, "xonsh": true,
	"pwsh": true, "powershell": true, "cmd": true,
}

// isShell reports whether exe, a program's path, is a shell.
func isShell(exe string) bool {
	name := strings.ToLower(filepath.Base(strings.ReplaceAll(exe, "\\", "/")))
	return shells[strings.TrimSuffix(name, ".exe")]
}

// noteTerminals remembers, for each babysat session running in a terminal,
// its pid and the shell that started it, once per process. A quit leaves
// that shell running; a closed window or a dropped SSH connection takes
// it down with the session. A babysat session seen running with no
// terminal copy of the remembered pid is forgotten here, so a quit in a
// terminal is never judged by a process that ended while the session ran
// on somewhere else.
func (s *Supervisor) noteTerminals(snap observe.Snapshot) {
	inTerminal := map[string]claude.Session{}
	present := map[string]bool{}
	for _, sn := range snap.Sessions {
		present[sn.ID] = true
		if sn.Host == claude.HostTerminal && sn.PID > 0 {
			inTerminal[sn.ID] = sn
		}
	}
	for id := range s.terms {
		if _, ok := inTerminal[id]; present[id] && !ok {
			delete(s.terms, id)
		}
	}
	for id, sn := range inTerminal {
		if s.find(id) == nil {
			continue
		}
		if t, ok := s.terms[id]; ok && t.pid == sn.PID && t.looked {
			continue
		}
		s.terms[id] = s.lookAtParent(sn)
	}
}

// lookAtParent reads the parent of sn's process, and keeps it as the
// shell that started it when it is a shell that is older than the
// session's process: on Windows a parent pid is never updated when the
// parent ends, and can name a process that took that pid over since.
func (s *Supervisor) lookAtParent(sn claude.Session) termProc {
	t := termProc{pid: sn.PID, procStart: sn.ProcStart}
	p := s.deps.Procs
	if !p.Alive(sn.PID, sn.ProcStart) {
		return t
	}
	ppid, ok := p.Parent(sn.PID)
	if !ok {
		return t
	}
	ms, ok := p.CreateTime(ppid)
	if !ok {
		return t
	}
	t.looked = true
	if own, ok := p.CreateTime(sn.PID); ok && ms > own {
		return t
	}
	if exe, ok := p.Exe(ppid, ms); ok && isShell(exe) {
		t.shell, t.shellMs, t.hasShell = ppid, ms, true
	}
	return t
}

// noteCrash remembers that the session id, not running any more, crashed or
// was killed in its terminal: its process has ended and left its session
// file. It is asked on every look from the first that misses the session,
// before anything else is run, since Claude Code clears such files away
// when it starts or lists its sessions. A process that is still ending may
// yet remove them, so it is not judged.
func (s *Supervisor) noteCrash(id string) {
	t, ok := s.terms[id]
	if !ok || t.crashed || s.deps.SessionFileLeft == nil || s.deps.Procs.Alive(t.pid, t.procStart) {
		return
	}
	if s.deps.SessionFileLeft(t.pid) {
		t.crashed = true
		s.terms[id] = t
	}
}

// quitInTerminal reports whether the session id, last seen in a terminal,
// was quit there on purpose: Claude Code removed its session file, as it
// does when the session ends in an orderly way, and the very shell that
// started it still runs, quitSettle after the session was first seen
// gone. wait is set while that is so but quitSettle has not passed, and
// the session is then judged again on a later pass. A plain kill, which
// Claude Code answers by closing in order, looks the same. A crash or a
// kill -9 leaves the file behind, and a closed window or a dropped SSH connection
// ends the shell too, and those are brought back. A session whose parent
// was not a shell, or whose file cannot be looked for, is brought back as
// well.
func (s *Supervisor) quitInTerminal(id string) (quit, wait bool) {
	t, ok := s.terms[id]
	if !ok || !t.hasShell || t.crashed || s.deps.SessionFileLeft == nil {
		return false, false
	}
	if s.deps.SessionFileLeft(t.pid) || !s.deps.Procs.Exists(t.shell, t.shellMs) {
		return false, false
	}
	if at, ok := s.wentAt[id]; !ok || s.deps.Now().Sub(at) < quitSettle {
		return false, true
	}
	return true, false
}

// QuitReason is the reason given in the activity log when the babysitting
// of a session ends because it was quit in its terminal.
const QuitReason = "quit in its terminal"

// endQuit ends the babysitting of id, which was quit in its terminal and
// so was meant to go, and says so in Activity. It reports whether there
// was a watch to end.
func (s *Supervisor) endQuit(id, label string) bool {
	if s.find(id) == nil {
		return false
	}
	s.removeWatch(id)
	delete(s.absent, id)
	delete(s.backoffUntil, id)
	s.logAuto(label, QuitReason, label+" was quit in its terminal, so it is no longer babysat and was not started again.")
	return true
}
