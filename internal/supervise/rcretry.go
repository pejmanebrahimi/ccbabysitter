package supervise

import (
	"context"
	"strings"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/hosts"
	"ccbabysitter.dev/ccbabysitter/internal/observe"
)

// rcRetryAfter is how long a background copy started asking for Remote
// Control is given to connect before it is restarted once, and how long it
// is given after that restart. Claude Code may need a few minutes to
// refresh its sign-in before Remote Control can connect.
const rcRetryAfter = 5 * time.Minute

// respawnSettle is how long after a restart for Remote Control the session
// being gone is not counted and not rescued: claude respawn ends the old
// process before the new one has written its session file.
const respawnSettle = time.Minute

// RCRetryReason is the reason given in Activity for what is done about a
// background copy whose Remote Control did not come up.
const RCRetryReason = "Remote Control did not come up"

// rcWait is a background copy started asking for Remote Control that had
// none yet: since when it is waited for, and whether it was restarted.
type rcWait struct {
	since   time.Time
	retried bool
}

// waitForRC notes that the background copy of id was just started asking
// for Remote Control and had none yet.
func (s *Supervisor) waitForRC(id string) {
	s.rcWaits[id] = rcWait{since: s.deps.Now()}
	delete(s.rcGaveUp, id)
}

// justRespawned reports whether the copy of id was restarted for Remote
// Control less than respawnSettle ago.
func (s *Supervisor) justRespawned(id string) bool {
	at, ok := s.respawnedAt[id]
	return ok && s.deps.Now().Sub(at) < respawnSettle
}

// backgroundCopyIn is the background copy of id in snap, if one runs.
func backgroundCopyIn(snap observe.Snapshot, id string) (claude.Session, bool) {
	for _, sn := range snap.All(id) {
		if sn.Host == claude.HostBackground {
			return sn, true
		}
	}
	return claude.Session{}, false
}

// followRemoteControl looks after the background copies waited for. A copy
// whose Remote Control comes up is done with. One that still has none
// after rcRetryAfter is restarted once with claude respawn, which keeps
// the session and its Remote Control link and asks for Remote Control
// again; one pass restarts at most one copy, never one that is busy or has
// a terminal attached, and just after the computer wakes every wait starts
// again. One that has none rcRetryAfter after that, or that could
// not be restarted, is given up on: Activity says what to do, and the card
// says Remote Control did not come up until it does or the copy goes.
//
// Only the watch's own copy is restarted, and only while the watch is not
// stuck and its session is carried in the background. A copy that is not
// running before its restart is left to the rescue, which waits afresh for
// the copy it starts; after its restart, it is given until the end of the
// wait to come back.
func (s *Supervisor) followRemoteControl(ctx context.Context, snap observe.Snapshot) {
	for id := range s.rcGaveUp {
		if bg, ok := backgroundCopyIn(snap, id); s.find(id) == nil || !ok || bg.RemoteControl {
			delete(s.rcGaveUp, id)
		}
	}
	for id, at := range s.respawnedAt {
		if s.deps.Now().Sub(at) >= respawnSettle {
			delete(s.respawnedAt, id)
		}
	}
	// Just after the computer wakes, Claude Code may still be connecting
	// on its own, and time asleep is no time waited: each wait starts again.
	if s.justWoke() {
		for id, wait := range s.rcWaits {
			wait.since = s.deps.Now()
			s.rcWaits[id] = wait
		}
		return
	}
	respawnsLeft := 1
	for id, wait := range s.rcWaits {
		w := s.find(id)
		if w == nil {
			delete(s.rcWaits, id)
			continue
		}
		overdue := s.deps.Now().Sub(wait.since) >= rcRetryAfter
		bg, running := backgroundCopyIn(snap, id)
		if !running {
			if !wait.retried || overdue {
				delete(s.rcWaits, id)
			}
			continue
		}
		label := sessionLabel(w.Name, id)
		if bg.RemoteControl {
			delete(s.rcWaits, id)
			if wait.retried {
				s.logInfo(label, "Remote Control is on now")
			}
			continue
		}
		if !overdue || ctx.Err() != nil {
			continue
		}
		if wait.retried {
			delete(s.rcWaits, id)
			s.rcGaveUp[id] = true
			s.logAuto(label, RCRetryReason, "Remote Control is still off after the restart. "+RCHint(claude.HostBackground, bg.ShortID))
			continue
		}
		ours := strings.EqualFold(bg.ShortID, w.ShortID) && claude.ValidShortID(bg.ShortID)
		carried := w.PromiseState == "fallback" || w.OriginHost == claude.HostBackground
		if !ours || w.Paused || !carried {
			delete(s.rcWaits, id)
			s.rcGaveUp[id] = false
			s.logAuto(label, RCRetryReason, "Remote Control is still off. "+RCHint(claude.HostBackground, bg.ShortID))
			continue
		}
		// A restart ends the process, so a copy that is working, or that a
		// terminal is attached to, is left for a later pass.
		if respawnsLeft == 0 || bg.Status == "busy" || s.deps.Procs.Attached(bg.ShortID) {
			continue
		}
		respawnsLeft--
		out, err := s.deps.Runner.Run(ctx, w.Cwd, hosts.RespawnArgs(bg.ShortID)...)
		if err != nil {
			delete(s.rcWaits, id)
			s.rcGaveUp[id] = false
			s.logAuto(label, RCRetryReason, "could not restart background copy "+bg.ShortID+", so Remote Control is still off: "+why(out, err)+". "+RCHint(claude.HostBackground, bg.ShortID))
			continue
		}
		s.rcWaits[id] = rcWait{since: s.deps.Now(), retried: true}
		s.respawnedAt[id] = s.deps.Now()
		s.logAuto(label, RCRetryReason, "restarted background copy "+bg.ShortID+" once, so it asks for Remote Control again")
	}
}
