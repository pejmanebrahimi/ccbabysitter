package supervise

import (
	"context"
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
// again. One that has none rcRetryAfter after that is given up on: Activity
// says what to do, and the card says Remote Control did not come up until
// it does. A copy that is not running is left to the rescue, which waits
// afresh for the copy it starts.
func (s *Supervisor) followRemoteControl(ctx context.Context, snap observe.Snapshot) {
	for id := range s.rcGaveUp {
		if bg, ok := backgroundCopyIn(snap, id); s.find(id) == nil || (ok && bg.RemoteControl) {
			delete(s.rcGaveUp, id)
		}
	}
	for id, wait := range s.rcWaits {
		w := s.find(id)
		bg, running := backgroundCopyIn(snap, id)
		if w == nil || !running {
			delete(s.rcWaits, id)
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
		if s.deps.Now().Sub(wait.since) < rcRetryAfter || ctx.Err() != nil {
			continue
		}
		if !wait.retried && claude.ValidShortID(bg.ShortID) {
			out, err := s.deps.Runner.Run(ctx, w.Cwd, hosts.RespawnArgs(bg.ShortID)...)
			if err == nil {
				s.rcWaits[id] = rcWait{since: s.deps.Now(), retried: true}
				s.logAuto(label, RCRetryReason, "restarted background copy "+bg.ShortID+" once, so it asks for Remote Control again")
				continue
			}
			s.logAuto(label, RCRetryReason, "could not restart background copy "+bg.ShortID+": "+why(out, err))
		}
		delete(s.rcWaits, id)
		s.rcGaveUp[id] = true
		s.logAuto(label, RCRetryReason, "Remote Control is still off after the restart. "+RCHint(claude.HostBackground, bg.ShortID))
	}
}
