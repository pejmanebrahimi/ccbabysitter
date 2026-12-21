package supervise

import (
	"context"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/hosts"
	"ccbabysitter.dev/ccbabysitter/internal/observe"
	"ccbabysitter.dev/ccbabysitter/internal/state"
)

// BackRefused is the answer to handing back a session that no background
// copy of ours carries.
const BackRefused = "Only a babysat session running in the background can go back to its app."

// BackNoApp is the answer for a babysat session that was started in the
// background, and so has no app to go back to.
const BackNoApp = "This session was started in the background, so it has no app to go back to."

// BackNoTerminal is the answer to handing back a session from a terminal
// where no terminal can be opened.
const BackNoTerminal = "No terminal can be opened here for it. Attach to it with the command `ccbabysitter show` gives, or stop the background copy and resume it by hand."

// copyGoneWait is how long Back waits for a stopped copy to be gone before
// it opens a terminal on the session, and copyGonePoll how often it looks:
// only one copy of a session runs at a time. A test shortens the wait.
var copyGoneWait = 10 * time.Second

const copyGonePoll = 250 * time.Millisecond

const (
	// handBackSettle is how long a copy may still run after it was stopped
	// for a hand-back. One that runs on was not stopped after all.
	handBackSettle = 30 * time.Second
	// handBackLook is how often Claude Desktop's records are read for
	// sessions that wait there.
	handBackLook = time.Minute
)

// BackDone is what to do next once the session called label was handed back
// to the app to. It is exported because the demonstration engine says the
// same.
func BackDone(label string, to claude.Host) string {
	switch to {
	case claude.HostDesktop:
		return label + " is back with Desktop and stays babysat. Open it from the sidebar, and press Try again if it shows as crashed."
	case claude.HostVSCode:
		return label + " is back with VS Code and stays babysat. Open it from past conversations."
	default:
		return label + " is back in a terminal and stays babysat."
	}
}

// Back hands a babysat session our background copy carries back to the app
// it came from. The copy is stopped with `claude stop`, which keeps the
// conversation, and the watch stays: it waits, without bringing the session
// back, until the session runs again. For a session from a terminal, a
// terminal is opened with the session carried on in its folder.
func (s *Supervisor) Back(id string, via Via) Result {
	return s.ask(func(ctx context.Context) Result { return s.back(ctx, id, via) })
}

func (s *Supervisor) back(ctx context.Context, id string, via Via) Result {
	if !s.env.CLIFound {
		return Result{Message: noCLI}
	}
	s.refreshSnap()
	live := s.snap.All(id)
	w := s.find(id)
	if w != nil && w.OriginHost == claude.HostBackground && StateOf(*w, live) == StateWatching {
		return Result{Message: BackNoApp}
	}
	if w == nil || StateOf(*w, live) != StateInBackground {
		return Result{Message: BackRefused}
	}
	to := handBackTo(w.OriginHost)
	if to == claude.HostTerminal && (s.env.Headless || s.deps.OpenResumeTerminal == nil) {
		return Result{Message: BackNoTerminal}
	}
	bg, ok := copyToStop(live, w.ShortID)
	if !ok {
		return Result{Message: StopAmbiguous}
	}
	if !validShortID(bg.ShortID) {
		return Result{Message: "That background copy has an id this program cannot use safely. Check `claude agents` and stop it by hand."}
	}
	label, saved := sessionLabel(w.Name, id), *w
	if to == claude.HostDesktop && claude.DesktopDeleted(s.deps.DesktopSessionsDir, id) {
		return Result{Message: label + " was deleted in Claude Desktop, so it cannot be opened there. Its background copy was left running."}
	}
	if to == claude.HostTerminal && s.deps.CheckResumeTerminal != nil {
		if err := s.deps.CheckResumeTerminal(w.Cwd, id); err != nil {
			return Result{Message: "Could not open a terminal for " + label + ": " + err.Error() + ". Its background copy was left running."}
		}
	}

	// The hand-back is saved before the copy is stopped, so a copy that
	// goes away is never mistaken for one to start again. A stop that fails
	// puts the watch back as it was.
	w.HandedBackTo = to
	w.HandedBackAt = s.deps.Now()
	w.PromiseState = "inplace"
	w.BackgroundSince = time.Time{}
	w.BackgroundCause = ""
	w.Failures = nil
	w.Freezes = nil
	s.persist()
	out, err := s.deps.Runner.Run(ctx, "", hosts.StopArgs(bg.ShortID)...)
	if err != nil {
		if cur := s.find(id); cur != nil {
			*cur = saved
			s.persist()
		}
		return Result{Message: "Could not stop " + label + ": " + why(out, err) + ". Stop it by hand with `claude stop " + bg.ShortID + "`."}
	}
	s.forget(id)
	s.forgetLiveness(id)
	s.trouble.forget(id)
	delete(s.backoffUntil, id)
	delete(s.frozeStopped, id)
	s.logInfo(label, "stopped background copy "+bg.ShortID+" and handed it back to "+hostLabel(to)+", still babysat"+via.Suffix())
	if to != claude.HostTerminal {
		return Result{OK: true, Message: BackDone(label, to), ShortID: bg.ShortID}
	}

	resume := hosts.ResumeCommandIn(saved.Cwd, id)
	if !s.copyGone(ctx, saved, bg) {
		return Result{OK: true, ShortID: bg.ShortID, Message: "Stopped the background copy of " + label + ", but it has not ended yet, so no terminal was opened. Carry it on in a moment with `" + resume + "`. It stays babysat."}
	}
	opened, err := s.deps.OpenResumeTerminal(saved.Cwd, id)
	if err != nil {
		return Result{OK: true, ShortID: bg.ShortID, Message: "Stopped the background copy of " + label + ", but could not open a terminal: " + err.Error() + ". Carry it on in any terminal with `" + resume + "`. It stays babysat."}
	}
	s.logInfo(label, "opened "+opened+" to carry it on")
	return Result{OK: true, Message: "Opened " + opened + ". " + BackDone(label, to), ShortID: bg.ShortID}
}

// copyGone waits until the stopped copy bg of w's session is gone, for at
// most copyGoneWait, and reports whether it saw that: its process ended,
// Claude Code's daemon is done stopping its job, and Claude Code lists no
// running copy. A resume before that would start a second one.
func (s *Supervisor) copyGone(ctx context.Context, w state.Watch, bg claude.Session) bool {
	ctx, cancel := context.WithTimeout(ctx, copyGoneWait)
	defer cancel()
	for {
		if !s.deps.Procs.Alive(bg.PID, bg.ProcStart) && !s.daemonBusy(w) {
			if list, answered := s.deps.Obs.Agents(ctx); answered {
				if _, running := claude.RunningCopy(list, w.SessionID); !running {
					return true
				}
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(copyGonePoll):
		}
	}
}

// followHandBacks ends the wait of every handed back watch whose session
// runs again, and babysits it where it runs. A background copy counts only
// when it started after the hand-back, or still runs handBackSettle after
// it: the one that was stopped can be in a snapshot while it goes. One that
// waits in Claude Desktop and was deleted there is let go.
func (s *Supervisor) followHandBacks(snap observe.Snapshot) bool {
	changed := false
	now := s.deps.Now()
	if now.Sub(s.handBackLooked) >= handBackLook {
		s.handBackLooked = now
		for _, w := range append([]state.Watch(nil), s.st.Watches...) {
			if w.HandedBackTo == claude.HostDesktop && len(snap.All(w.SessionID)) == 0 && s.deletedInDesktop(w) {
				changed = s.endDeleted(w.SessionID, sessionLabel(w.Name, w.SessionID)) || changed
			}
		}
	}
	for i := range s.st.Watches {
		w := &s.st.Watches[i]
		if w.HandedBackTo == "" {
			continue
		}
		app, bg := claude.Session{}, claude.Session{}
		for _, sn := range snap.All(w.SessionID) {
			switch {
			case sn.Host == claude.HostOther:
			case sn.Host != claude.HostBackground:
				app = sn
			case sn.StartedAt.After(w.HandedBackAt), now.Sub(w.HandedBackAt) >= handBackSettle:
				bg = sn
			}
		}
		if app.ID == "" && bg.ID == "" {
			continue
		}
		label := sessionLabel(w.Name, w.SessionID)
		at := w.HandedBackAt
		w.HandedBackTo = ""
		w.HandedBackAt = time.Time{}
		changed = true
		if app.ID != "" {
			w.OriginHost = app.Host
			if app.RemoteControl {
				w.OriginRemoteControl = true
			}
			s.logAuto(label, "session open in "+hostLabel(app.Host)+" again", "babysitting it in "+hostLabel(app.Host))
			continue
		}
		w.ShortID = bg.ShortID
		w.HasSavedOptions = true
		if w.OriginHost != claude.HostBackground {
			w.PromiseState = "fallback"
			w.BackgroundSince = at
		}
		s.logAuto(label, "session found running elsewhere", "babysitting it in "+hostLabel(claude.HostBackground))
	}
	return changed
}
