package supervise

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/hosts"
	"ccbabysitter.dev/ccbabysitter/internal/observe"
	"ccbabysitter.dev/ccbabysitter/internal/state"
)

// reconcile brings the world back in line with what was promised, once per
// snapshot. It runs on the goroutine that owns the state, so it is free to
// take as long as closing and resuming a session really takes.
func (s *Supervisor) reconcile(ctx context.Context, snap observe.Snapshot) {
	s.snap = snap
	s.env = s.readEnv()
	s.terminal = s.readTerminal()
	s.maybeCheckAutostart()

	// Everything already running when the program started is taken as
	// known: a session that was there before us was not started by us and
	// is not something we adopt on our own. Only a real snapshot counts as
	// that starting point; an empty one taken before the observer has ever
	// read the session files would otherwise use the first pass up and let
	// the sessions it has not seen yet be adopted.
	if !s.firstPass && !snap.At.IsZero() {
		s.firstPass = true
		for _, sn := range snap.Sessions {
			s.seen[sn.ID] = true
		}
	}

	s.noteSleep(ctx)
	defer s.markIdle()
	changed := s.followHandBacks(snap)
	s.countAbsence(snap)
	if s.anyInDesktop() {
		s.noteDesktopVersion()
	}
	s.followUpDesktop()

	changed = s.settleLegacyPauses(snap) || changed
	// One pass resumes at most one absent session. Resuming is the slowest
	// thing this program does, and a machine that has just woken up can
	// find every watch absent at once; starting them one at a time lets the
	// hosts that are merely slow come back on their own, and keeps a single
	// pass from holding the loop for minutes. The rest wait for the next
	// snapshot, which the sweep brings along within seconds.
	//
	// Nothing is acted on at all once ctx is done: a pass that runs into a
	// shutdown would otherwise start work it cannot finish and record the
	// result as a failure of the session rather than of the timing.
	resumesLeft := 1
	waiting := 0
	changed = s.unstickTrusted() || changed
	s.followRemoteControl(ctx, snap)
	// The list is copied because acting on a watch can change the list, and
	// an action reads the watch back out of the live state by id.
	for _, w := range append([]state.Watch(nil), s.st.Watches...) {
		if ctx.Err() != nil {
			// Out of the loop, not out of the pass: whatever the watches
			// already dealt with changed still has to reach the disk, or a
			// resume that has just started a real background copy would be
			// forgotten the moment the process goes.
			break
		}
		switch Decide(w, snap, s.absent[w.SessionID]) {
		case Fallback:
			// For a short while after start, apps that restore their own
			// sessions go first. Absence is still counted, so a session that
			// is really gone is started the moment the grace is over.
			if s.inGrace() {
				continue
			}
			// Claude Code that has just updated itself starts its
			// background sessions again on the new version, and a session
			// is gone for a moment in between. It is left to do that.
			if s.leftToClaudeCode(ctx, w) {
				continue
			}
			// A copy just restarted for Remote Control is coming back.
			if s.justRespawned(w.SessionID) {
				continue
			}
			if resumesLeft == 0 {
				waiting++
				continue
			}
			touched, attempted := s.fallback(ctx, w)
			changed = touched || changed
			if attempted {
				resumesLeft--
			}
		case Dedupe:
			changed = s.dedupe(ctx, w, snap) || changed
		case Rejoin:
			changed = s.rejoin(w, snap) || changed
		}
	}
	if waiting > 0 {
		s.logInfo("", plural(waiting, "more babysat session is", "more babysat sessions are")+" waiting to be resumed")
	}

	changed = s.autoBabysit(snap) || changed
	s.sampleStats(snap)
	changed = s.checkFrozen(ctx, snap) || changed
	s.forgetHandBacks(snap)
	s.askForPast(snap)
	s.askForTrust()
	if changed {
		s.persist()
	}
}

// plural renders a count with the wording that fits it.
func plural(n int, one, many string) string {
	word := many
	if n == 1 {
		word = one
	}
	return strconv.Itoa(n) + " " + word
}

// countAbsence counts one absence per snapshot, never per pass: the same
// snapshot can reach the loop twice, and treating that as two absences
// would halve the time a host is given to come back on its own.
func (s *Supervisor) countAbsence(snap observe.Snapshot) {
	if snap.At.Equal(s.lastCounted) {
		return
	}
	s.lastCounted = snap.At
	s.noteVersions(snap)
	s.noteTerminals(snap)
	live := map[string][]claude.Host{}
	for _, sn := range snap.Sessions {
		live[sn.ID] = append(live[sn.ID], sn.Host)
	}
	var gone, again []state.Watch
	for _, w := range s.st.Watches {
		// One handed back to its app is not missing while it waits there.
		if w.HandedBackTo != "" {
			continue
		}
		// A copy restarted to ask for Remote Control again is gone for a
		// moment while its new process starts; that is not counted.
		if s.justRespawned(w.SessionID) {
			if _, ok := live[w.SessionID]; !ok {
				continue
			}
		}
		if running, ok := live[w.SessionID]; ok {
			s.absent[w.SessionID] = 0
			s.lastHost[w.SessionID] = watchedHost(w, running)
			delete(s.causes, w.SessionID)
			delete(s.announced, w.SessionID)
			delete(s.wentUnseen, w.SessionID)
			continue
		}
		s.noteCrash(w.SessionID, snap)
		switch s.absent[w.SessionID] {
		case 0:
			gone = append(gone, w)
		case 1:
			again = append(again, w)
		}
		s.absent[w.SessionID]++
	}
	s.forgetGone()
	if len(gone) > 0 {
		s.explainExits(gone)
	}
	if len(again) > 0 {
		s.lookAgain(again)
	}
}

// fallback resumes a babysat session as a background copy after its host
// process has gone. Nothing is resumed until the CLI itself agrees the
// session is no longer running, since starting a second copy of a live
// session is worse than waiting.
//
// changed says whether the saved state now differs and needs writing out.
// attempted says whether a resume was actually run, which is what the
// pass's one-resume budget counts: a watch that was in its backoff, had
// nothing to resume from, or could not get an answer out of the CLI never
// reached the CLI at all, so it must not use the budget up.
func (s *Supervisor) fallback(ctx context.Context, w state.Watch) (changed, attempted bool) {
	label := sessionLabel(w.Name, w.SessionID)
	if until, ok := s.backoffUntil[w.SessionID]; ok && s.deps.Now().Before(until) {
		return false, false
	}
	// Just after the computer wakes, Claude Code's list can miss a session
	// that runs, and Claude Code may still be starting sessions again
	// itself, so a resume would fork a copy. It waits a moment.
	if s.justWoke() {
		return false, false
	}
	// Claude Desktop may still be quitting to update, or coming back, and
	// what it does next is the reason the rescue gives.
	if s.settlingDesktop(w) {
		return false, false
	}
	// Claude saves a conversation only once something has been said in it,
	// so a session closed before that has nothing to start again from, and
	// no amount of trying would change it. Its babysitting ends here rather
	// than waiting on a Try again that could never work.
	switch s.deps.transcriptSaved(w.Cwd, w.SessionID) {
	case savedNone:
		// Deleting a session in Claude Desktop takes its conversation
		// along, so that is the reason to give.
		if s.deletedInDesktop(w) {
			return s.endDeleted(w.SessionID, label), false
		}
		return s.endEmpty(w.SessionID, label), false
	case savedUnknown:
		// The look could not be finished, which is not the same as there
		// being nothing to resume. The watch is left as it is and looked
		// at again on the next pass.
		return false, false
	}
	// Claude's own list is the authority that must clear before anything
	// is resumed. An unanswered check never counts as a clear one, and a
	// session it lists in any form is not resumed. A background copy it
	// lists as running is taken as this watch's own: resuming beside it
	// would fork a second copy of a live session.
	list, answered := s.deps.Obs.Agents(ctx)
	if !answered {
		return false, false
	}
	if running, ok := claude.RunningCopy(list, w.SessionID); ok {
		return s.adoptRunningCopy(w, running), false
	}
	// The job the watch knew runs another conversation now. Resuming the
	// watched one beside it forks a copy every time, and it is not the one
	// the person is using.
	if job, ok := claude.JobOnAnother(list, w.SessionID, w.ShortID); ok {
		return s.followJob(w, job), false
	}
	if claude.Listed(list, w.SessionID) {
		return false, false
	}
	// While Claude Code's daemon is still stopping the job, or has only just
	// started and not loaded its jobs yet, a resume starts a copy instead of
	// waking the job. The daemon is done within seconds, so the watch waits
	// for a later pass.
	if s.daemonBusy(w) {
		return false, false
	}
	// Quitting a session in its terminal, with /exit or Ctrl+C twice,
	// ends it as a closed window does. The person meant it to go, so its
	// babysitting ends.
	if w.OriginHost == claude.HostTerminal && w.PromiseState == "inplace" && s.lastHost[w.SessionID] == claude.HostTerminal && ctx.Err() == nil {
		quit, wait := s.quitInTerminal(w.SessionID)
		if wait {
			return false, false
		}
		if quit {
			return s.endQuit(w.SessionID, label), false
		}
	}
	// Archiving or deleting a session in Claude Desktop ends its process,
	// which looks like a crash from here. The person meant it to go, so its
	// babysitting ends. Only a session still carried by Desktop is judged
	// this way: once a copy runs in the background, Desktop shows the
	// session as crashed, and archiving that row says nothing about the
	// copy. A record that cannot be read changes nothing. It is asked last,
	// just before a resume, since reading Desktop's records costs more than
	// every check above, and a copy Claude's list still shows running is
	// adopted above rather than let go.
	if s.inDesktop(w) {
		if archived, known := claude.DesktopArchived(s.deps.DesktopSessionsDir, w.SessionID); known && archived {
			return s.endArchived(w.SessionID, label), false
		}
		if s.deletedInDesktop(w) {
			return s.endDeleted(w.SessionID, label), false
		}
	}
	s.deps.Log.Debug(label, "resuming: "+agentsSeen(list, w.SessionID, w.ShortID))
	// A shutdown between the check above and the resume below would leave a
	// resume that was cut short looking exactly like a session that refused
	// to come back. Nothing is recorded in that case, so a service that is
	// restarted often cannot count its own restarts as failures and pause
	// every watch for good.
	if ctx.Err() != nil {
		return false, false
	}
	s.decideDesktopCause(w.SessionID)
	reason := s.exitReason(w.SessionID, w.ShortID, w.LastResume)
	s.announce(w.SessionID, reason)
	short, res := s.deps.resumeBackground(ctx, w.SessionID, w.Name, w.Cwd, w.HasSavedOptions)
	s.noteRemovedCopies(res.RemovedCopies)
	cur := s.find(w.SessionID)
	if cur == nil {
		return false, true
	}
	now := s.deps.Now()
	// A resume that found the session running somewhere else did nothing
	// wrong: there was nothing to do. Counting it would let three of them
	// pause a watch over a session that was never in trouble.
	if res.AlreadyLiveIn != "" {
		s.notedAlreadyLive(w.SessionID, res)
		s.logAuto(label, "session found running elsewhere", res.Message)
		return true, true
	}
	// A resume that worked is recorded even when the shutdown landed while
	// it was running: a background copy really is out there now, and not
	// writing that down would leave it running with nothing tracking it.
	// A resume that failed under a shutdown is a different matter, and is
	// handled below.
	if res.OK {
		cur.ShortID = short
		cur.HasSavedOptions = true
		// A session that lives in the background to begin with is back where
		// it belongs, so it is still watched there. Any other session is now
		// carried by our copy.
		if cur.OriginHost != claude.HostBackground {
			cur.PromiseState = "fallback"
			// A copy started again after the last one died carries on the
			// same stay in the background, so the time it began is kept.
			if cur.BackgroundSince.IsZero() {
				cur.BackgroundSince = now
				if reason != unknownExit {
					cur.BackgroundCause = reason
				}
			}
		}
		cur.LastResume = now
		cur.Failures = nil
		delete(s.backoffUntil, w.SessionID)
		s.absent[w.SessionID] = 0
		msg := "resumed as background " + short
		if clause := remoteControlClauseOf(res.Message); clause != "" {
			msg += ". " + clause
		}
		s.logAuto(label, reason, msg)
		s.rescued(w.SessionID, reason)
		// Only a session that had Remote Control is promised it again.
		if res.RCPending && cur.OriginRemoteControl {
			s.waitForRC(w.SessionID)
		}
		return true, true
	}

	// A resume cut short by a shutdown is a failure of the timing, not of
	// the session. Counting it would let a service that is restarted often
	// count its own restarts as failures and pause every watch for good.
	if ctx.Err() != nil {
		return false, true
	}

	cur.Failures = append(withinWindow(cur.Failures, now), now)
	s.backoffUntil[w.SessionID] = now.Add(s.deps.Backoff)
	s.logAuto(label, reason, res.Message)
	s.toldCause(reason)
	// A folder the CLI does not trust stays untrusted until the person
	// gives the one-time OK, so trying again changes nothing. The session
	// is stuck at once, and Activity says it runs nowhere now.
	if trustRefused(res.Message) {
		cur.Paused = true
		cur.PauseReason = UntrustedPause + ": " + res.Message
		s.logAuto(label, UntrustedPause, "it could not be brought back and is not running anywhere. Press Allow rescue on its card, or run "+hosts.TrustFolderCommand(w.Cwd)+", and it comes back by itself.")
		return true, true
	}
	// A folder that was deleted, such as a removed worktree, does not come
	// back by itself either, so the session is stuck at once. Try again
	// works once the folder is put back.
	if res.FolderGone {
		cur.Paused = true
		cur.PauseReason = FolderGonePause + ": " + res.Message
		s.logAuto(label, FolderGonePause, "it could not be brought back and is not running anywhere, because its folder no longer exists: "+w.Cwd+". Put the folder back and press Try again, or stop babysitting it.")
		return true, true
	}
	// A saved conversation gone from disk does not come back either, and
	// there is nothing the person can do on the card, so the babysitting
	// ends at the first such answer, as for a session with nothing saved.
	if res.ConversationGone {
		s.endGone(w.SessionID, label)
		return true, true
	}
	if ShouldPauseForFailures(cur.Failures, now) {
		cur.Paused = true
		cur.PauseReason = "three failed resumes in five minutes: " + res.Message
		s.logAuto(label, "three failed resumes in five minutes", "stuck until you press Try again: "+res.Message)
	}
	return true, true
}

// agentsSeen says which rows of Claude's list were about a session, by its
// id or by the short id already known for it, for the line written before
// it is resumed. Each row is its short id, kind and status, each kept to
// printable text by logField.
func agentsSeen(list []claude.AgentEntry, id, short string) string {
	var rows []string
	for _, a := range list {
		if a.SessionID != id && (short == "" || !strings.EqualFold(a.ID, short)) {
			continue
		}
		name := a.ID
		if name == "" {
			name = shortOf(a.SessionID)
		}
		var parts []string
		for _, field := range []string{name, a.Kind, a.Status} {
			if field = logField(field); field != "" {
				parts = append(parts, field)
			}
		}
		rows = append(rows, strings.Join(parts, " "))
	}
	if len(rows) == 0 {
		return "agents listed nothing for this session"
	}
	return "agents listed " + strings.Join(rows, ", ")
}

// logFieldMax is the most characters of one field read from the CLI's
// output that a log line repeats.
const logFieldMax = 64

// logField keeps a field read from the CLI's output to printable ASCII:
// whitespace and every other byte outside that range are dropped, and what
// is left is cut at logFieldMax characters, so the line it goes into stays
// one short line with nothing in it a terminal would act on.
func logField(s string) string {
	var b strings.Builder
	for _, r := range strings.Join(strings.Fields(s), "") {
		if r < 0x21 || r > 0x7e {
			continue
		}
		if b.Len() == logFieldMax {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// adoptRunningCopy takes a background copy Claude lists as running as the
// watch's own, rather than resuming the session beside it. The watch is
// told about the copy, and the activity feed hears about it, only when that
// changes what the watch knew, so a copy found the same way on every pass
// is one line rather than one per pass.
func (s *Supervisor) adoptRunningCopy(w state.Watch, row claude.AgentEntry) bool {
	cur := s.find(w.SessionID)
	if cur == nil {
		return false
	}
	short := strings.ToLower(row.ID)
	if !validShortID(short) {
		short = cur.ShortID
	}
	promise := cur.PromiseState
	if cur.OriginHost != claude.HostBackground {
		promise = "fallback"
	}
	if short == cur.ShortID && promise == cur.PromiseState && cur.HasSavedOptions && len(cur.Failures) == 0 {
		return false
	}
	res := Result{
		OK:            true,
		Message:       "the session is already running in " + hostLabel(claude.HostBackground) + ", nothing to resume",
		ShortID:       short,
		AlreadyLiveIn: claude.HostBackground,
	}
	s.notedAlreadyLive(w.SessionID, res)
	s.logAuto(sessionLabel(w.Name, w.SessionID), "session found running elsewhere", res.Message)
	return true
}

// FolderGonePause is the reason a watch is stuck when its resume could not
// be started because the session's folder does not exist.
const FolderGonePause = "its folder is gone"

// UntrustedPause is the reason a watch is stuck when the claude CLI refused
// to resume it because it does not trust the session's folder.
const UntrustedPause = "Claude Code does not trust this folder"

// trustRecheck is how often the trust of the folders of watches stuck for
// it is read again, to bring them back once the person gave the OK.
const trustRecheck = 10 * time.Second

// unstickTrusted brings back the watches stuck because the claude CLI did
// not trust their folder, once it does: the person answered Yes in a
// terminal, or with Allow rescue. Each is let go of its pause and its
// failures, so this pass resumes it, and Activity says why.
func (s *Supervisor) unstickTrusted() bool {
	// A session stuck on the trust that runs again, as when the person
	// opened it in its app, is watched there as before, on every pass.
	changed := false
	var stuck []*state.Watch
	for i := range s.st.Watches {
		w := &s.st.Watches[i]
		if !w.Paused || !strings.HasPrefix(w.PauseReason, UntrustedPause) {
			continue
		}
		if len(s.snap.All(w.SessionID)) > 0 {
			w.Paused, w.PauseReason, w.Failures = false, "", nil
			delete(s.backoffUntil, w.SessionID)
			s.logAuto(sessionLabel(w.Name, w.SessionID), "its session runs again", "babysitting it where it runs")
			changed = true
			continue
		}
		stuck = append(stuck, w)
	}
	now := s.deps.Now()
	if len(stuck) == 0 || (!s.trustRecheckAt.IsZero() && now.Sub(s.trustRecheckAt) < trustRecheck) {
		return changed
	}
	s.trustRecheckAt = now
	trust := s.trustNow()
	for _, w := range stuck {
		if trusted, known := trust.Trusted(w.Cwd); !known || !trusted {
			continue
		}
		w.Paused, w.PauseReason, w.Failures = false, "", nil
		delete(s.backoffUntil, w.SessionID)
		s.absent[w.SessionID] = AbsentSweepsRequired
		s.logAuto(sessionLabel(w.Name, w.SessionID), "its folder is trusted now", "bringing it back in the background")
		changed = true
	}
	return changed
}

// conversationGone reports whether a resume's answer is the CLI refusing
// because the session's saved conversation is no longer on disk.
func conversationGone(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "no longer on disk")
}

// GoneFromDiskReason is the reason given in the activity log when the
// babysitting of a session ends because the claude CLI says its saved
// conversation is no longer on disk.
const GoneFromDiskReason = "saved conversation gone"

// endGone ends the babysitting of id, whose saved conversation the claude
// CLI says is no longer on disk, and says so in Activity.
func (s *Supervisor) endGone(id, label string) {
	if s.find(id) == nil {
		return
	}
	s.removeWatch(id)
	delete(s.absent, id)
	delete(s.backoffUntil, id)
	s.logAuto(label, GoneFromDiskReason, label+" cannot come back: the claude CLI says its saved conversation is no longer on disk, so it is no longer babysat.")
}

// trustRefused reports whether a resume's answer is the CLI refusing to run
// in a folder it does not trust.
func trustRefused(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "workspace not trusted")
}

// removedCopyMemory is how long a copy a resume forked and removed is
// remembered, so it is not adopted while it still shows as a session.
const removedCopyMemory = 10 * time.Minute

// noteRemovedCopies remembers the copies a resume forked and then stopped
// and removed, by short id.
func (s *Supervisor) noteRemovedCopies(shorts []string) {
	for _, short := range shorts {
		s.removedCopies[strings.ToLower(short)] = s.deps.Now()
	}
}

// jobMovedOn is the reason given when a babysat conversation's background
// job runs another conversation now.
const jobMovedOn = "the background job runs another conversation now"

// followJob deals with a watch whose background job runs another
// conversation now, job: babysitting follows the job to that conversation,
// which is the one the person is using, unless it is babysat already, and
// then this watch is let go. Either way the watched conversation is not
// resumed, and Activity says what happened.
func (s *Supervisor) followJob(w state.Watch, job claude.AgentEntry) bool {
	cur := s.find(w.SessionID)
	if cur == nil {
		return false
	}
	label := sessionLabel(w.Name, w.SessionID)
	short := strings.ToLower(job.ID)
	if s.find(job.SessionID) != nil {
		s.removeWatch(w.SessionID)
		s.logAuto(label, jobMovedOn, "its background job "+short+" now runs another conversation, which is babysat already, so this one is no longer babysat")
		return true
	}
	next := *cur
	next.SessionID = job.SessionID
	// The job's own name and folder are the conversation's now; one the
	// list leaves out keeps what the watch knew.
	if name := claude.SessionName(job.Name); name != "" {
		next.Name = name
	}
	if job.Cwd != "" {
		next.Cwd = job.Cwd
	}
	next.Failures = nil
	s.removeWatch(w.SessionID)
	s.st.Watches = append(s.st.Watches, next)
	s.seen[job.SessionID] = true
	s.logAuto(label, jobMovedOn, "its background job "+short+" now runs another conversation, so babysitting follows it there")
	return true
}

// copyTrouble is what the loop remembers about extra background copies it
// could not deal with, so the same sentence is not written on every pass.
// A copy that could not be cleaned up and a copy whose id cannot be used
// at all are different news, so each has its own memo.
//
// cleaned is the extra copies already stopped and removed, per watch, so a
// copy the next snapshot still shows, because it has not gone yet or the
// same snapshot came round again, is never asked to stop a second time.
type copyTrouble struct {
	saidDedupe         map[string]string
	saidDedupeUnusable map[string]string
	cleaned            map[string]map[string]bool
}

func newCopyTrouble() *copyTrouble {
	return &copyTrouble{
		saidDedupe:         map[string]string{},
		saidDedupeUnusable: map[string]string{},
		cleaned:            map[string]map[string]bool{},
	}
}

// forget drops everything remembered about a watch, so a watch that came
// good, or that was dropped and taken up again, starts from silence.
func (c *copyTrouble) forget(id string) {
	delete(c.saidDedupe, id)
	delete(c.saidDedupeUnusable, id)
	delete(c.cleaned, id)
}

// copyKey names one running copy: its short id and the process carrying
// it, so a copy started again later under the same short id is new.
func copyKey(sn claude.Session) string {
	return sn.ShortID + "/" + strconv.Itoa(sn.PID)
}

// handled reports whether a copy has already been stopped and removed.
func (c *copyTrouble) handled(id string, sn claude.Session) bool {
	return c.cleaned[id][copyKey(sn)]
}

// markHandled records that a copy is being stopped and removed.
func (c *copyTrouble) markHandled(id string, sn claude.Session) {
	if c.cleaned[id] == nil {
		c.cleaned[id] = map[string]bool{}
	}
	c.cleaned[id][copyKey(sn)] = true
}

// keepHandled forgets the copies that are no longer running, so the memo
// only ever holds copies still in sight.
func (c *copyTrouble) keepHandled(id string, live []claude.Session) {
	done := c.cleaned[id]
	if done == nil {
		return
	}
	still := map[string]bool{}
	for _, sn := range live {
		still[copyKey(sn)] = true
	}
	for k := range done {
		if !still[k] {
			delete(done, k)
		}
	}
	if len(done) == 0 {
		delete(c.cleaned, id)
	}
}

// sayOnce reports whether something is worth saying about a watch: the
// first time, and again whenever what it is about has changed. A copy that
// goes on refusing to stop is one sentence, not one per pass; a different
// copy refusing is news again.
func sayOnce(said map[string]string, id, about string) bool {
	if previous, seen := said[id]; seen && previous == about {
		return false
	}
	said[id] = about
	return true
}

// backgroundCopyLive reports whether a background session with the given
// session id and short id is still in the newest snapshot.
func backgroundCopyLive(snap observe.Snapshot, id, short string) bool {
	for _, sn := range snap.All(id) {
		if sn.Host == claude.HostBackground && sn.ShortID == short {
			return true
		}
	}
	return false
}

// describeID renders an id that failed its own shape check for a sentence,
// without ever putting it somewhere it could be copied into a command.
func describeID(short string) string {
	if short == "" {
		return "no id at all"
	}
	return "id " + strconv.Quote(short)
}

// sortedKeys returns a map's keys in order, so a run of log lines reads
// the same way every time.
func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// rejoin hands a watch back to an app. Our background copy is gone and the
// session is live in an app again, because the person reopened it there
// after stopping the copy or the app restored it on its own. Nothing is
// started or stopped: the promise simply carries on from that app.
func (s *Supervisor) rejoin(w state.Watch, snap observe.Snapshot) bool {
	cur := s.find(w.SessionID)
	if cur == nil {
		return false
	}
	for _, sn := range snap.All(w.SessionID) {
		if sn.Host == claude.HostBackground || sn.Host == claude.HostOther {
			continue
		}
		cur.PromiseState = "inplace"
		delete(s.frozeStopped, w.SessionID)
		cur.BackgroundSince = time.Time{}
		cur.BackgroundCause = ""
		cur.OriginHost = sn.Host
		// Remote Control is never recorded as switched off by an app that
		// simply does not report it: it is a promise this watch made once.
		if sn.RemoteControl {
			cur.OriginRemoteControl = true
		}
		cur.Failures = nil
		s.absent[w.SessionID] = 0
		delete(s.backoffUntil, w.SessionID)
		s.trouble.forget(w.SessionID)
		s.logAuto(sessionLabel(w.Name, w.SessionID), "session open in "+hostLabel(sn.Host)+" again",
			"babysitting it in "+hostLabel(sn.Host))
		return true
	}
	return false
}

// dedupe leaves exactly one background copy running. The copy the watch
// already knows about is the one kept; every other copy is stopped and
// removed, since an extra copy of a session is ours to clean up. Only
// background copies are ever looked at: a session open in an app beside
// them is the person's own. An app session with no job id answers to the
// first eight characters of the session id, which can be the very short id
// a copy was given, so a copy sharing a short id with an app session is
// never named in a command either. Each copy is dealt with once, however
// many passes see it before it is gone.
func (s *Supervisor) dedupe(ctx context.Context, w state.Watch, snap observe.Snapshot) bool {
	var live []claude.Session
	appShort := map[string]bool{}
	for _, sn := range snap.All(w.SessionID) {
		if sn.Host == claude.HostBackground {
			live = append(live, sn)
			continue
		}
		appShort[sn.ShortID] = true
	}
	s.trouble.keepHandled(w.SessionID, live)
	if len(live) < 2 {
		return false
	}
	keep := -1
	for i, sn := range live {
		if sn.ShortID == w.ShortID {
			keep = i
			break
		}
	}
	cur := s.find(w.SessionID)
	if cur == nil {
		return false
	}
	if keep < 0 {
		keep = 0
		cur.ShortID = live[0].ShortID
	}
	label := sessionLabel(w.Name, w.SessionID)
	reason := "more than one background copy of the same session"

	var removed, refused []string
	failures := map[string]string{}
	for i, sn := range live {
		if i == keep || s.trouble.handled(w.SessionID, sn) {
			continue
		}
		if !validShortID(sn.ShortID) || appShort[sn.ShortID] {
			refused = append(refused, sn.ShortID)
			continue
		}
		s.trouble.markHandled(w.SessionID, sn)
		stopOut, stopErr := s.deps.Runner.Run(ctx, "", hosts.StopArgs(sn.ShortID)...)
		if ctx.Err() != nil {
			// A call cut short by a shutdown says nothing about the copy.
			return false
		}
		// The removal is asked for whether or not the stop worked. An
		// extra copy left in Claude's own list is what the next pass would
		// trip over, and a stop that failed is no reason to leave it there
		// as well; if the removal fails too, the sentence below names both
		// commands to run by hand.
		rmOut, rmErr := s.deps.Runner.Run(ctx, "", hosts.RemoveArgs(sn.ShortID)...)
		if ctx.Err() != nil {
			return false
		}
		removed = append(removed, sn.ShortID)
		switch {
		case stopErr != nil:
			failures[sn.ShortID] = why(stopOut, stopErr)
		case rmErr != nil:
			failures[sn.ShortID] = why(rmOut, rmErr)
		}
	}

	if len(refused) > 0 {
		// Said once per watch: a copy this program cannot name safely stays
		// where it is, so repeating it on every pass would say the same
		// thing for as long as the copy is running. The whole set is what
		// is remembered, so two of them are one piece of news rather than a
		// memo that flips between them.
		sort.Strings(refused)
		if sayOnce(s.trouble.saidDedupeUnusable, w.SessionID, strings.Join(refused, " ")) {
			for _, short := range refused {
				s.logAuto(label, reason, "left an extra background copy with "+describeID(short)+
					" running because this program cannot use that id safely. Remove it by hand after checking `claude agents`")
			}
		}
	}
	if len(removed) == 0 {
		return false
	}
	if len(failures) > 0 {
		stuck := sortedKeys(failures)
		if sayOnce(s.trouble.saidDedupe, w.SessionID, strings.Join(stuck, " ")) {
			for _, short := range stuck {
				s.logAuto(label, reason, "could not clean up the extra background copy "+short+": "+failures[short]+
					". Remove it by hand: run `claude stop "+short+"`, then `claude rm "+short+"`")
			}
		}
	} else {
		delete(s.trouble.saidDedupe, w.SessionID)
	}
	kept := removed
	if len(failures) > 0 {
		kept = nil
		for _, short := range removed {
			if _, bad := failures[short]; !bad {
				kept = append(kept, short)
			}
		}
	}
	if len(kept) > 0 {
		s.logAuto(label, reason, "stopped and removed "+listOf(kept)+" and kept "+live[keep].ShortID)
	}
	return true
}

// autoBabysit adopts background sessions that appear on a machine with no
// display, where nobody is watching a window to notice one dying. A
// session that was already running when this program started is never
// adopted, and neither is one the user has chosen to stop babysitting. A
// session Start started is babysat whatever the setting says, and is left
// to the branch below, which says it is the one Start started.
func (s *Supervisor) autoBabysit(snap observe.Snapshot) bool {
	changed := false
	// Start stops waiting for a session first, so one that shows up late
	// is adopted below like any other new background session.
	for short, at := range s.started {
		if s.deps.Now().Sub(at) > startedWait {
			delete(s.started, short)
		}
	}
	for short, at := range s.removedCopies {
		if s.deps.Now().Sub(at) > removedCopyMemory {
			delete(s.removedCopies, short)
		}
	}
	if s.firstPass && s.st.Settings.AutoBabysit && s.env.Headless {
		for _, sn := range snap.Sessions {
			if sn.Host != claude.HostBackground || s.seen[sn.ID] || s.find(sn.ID) != nil {
				continue
			}
			if _, mine := s.started[sn.ShortID]; mine {
				continue
			}
			if _, leftover := s.removedCopies[sn.ShortID]; leftover {
				continue
			}
			s.st.Watches = append(s.st.Watches, newWatch(sn, s.deps.Now()))
			s.logAuto(sessionLabel(sn.Name, sn.ID), "server auto-babysit",
				"adopted background session "+sn.ShortID+" on a machine with no display")
			changed = true
		}
	}
	for _, sn := range snap.Sessions {
		if _, ok := s.started[sn.ShortID]; ok && sn.Host == claude.HostBackground {
			delete(s.started, sn.ShortID)
			if s.find(sn.ID) == nil {
				s.st.Watches = append(s.st.Watches, newWatch(sn, s.deps.Now()))
				s.logInfo(sessionLabel(sn.Name, sn.ID), "babysitting the new background session "+sn.ShortID)
				changed = true
			}
		}
		s.seen[sn.ID] = true
	}
	return changed
}

// sampleStats asks for each live session's token counts, no more often
// than statsInterval per session, and reads each process tree, and forgets
// whatever belongs to a session that is gone and not babysat.
//
// The token counts are asked for rather than read here: the transcript
// read happens on the stats worker, and its answer reaches the loop later.
// Process trees stay here, because reading one is cheap and its numbers
// are only worth anything alongside the snapshot they were taken with.
func (s *Supervisor) sampleStats(snap observe.Snapshot) {
	now := s.deps.Now()
	livePID := map[int]bool{}
	liveID := map[string]bool{}
	for _, sn := range snap.Sessions {
		liveID[sn.ID] = true
		livePID[sn.PID] = true

		due := false
		if at, ok := s.statsAt[sn.ID]; !ok || now.Sub(at) >= statsInterval {
			due = true
		}
		if due && !s.statsInFlight[sn.ID] {
			if path, found := claude.FindTranscript(s.deps.ProjectsDir, sn.Cwd, sn.ID); found {
				if s.postStats(statsRequest{id: sn.ID, path: path}) {
					s.statsAt[sn.ID] = now
					s.statsInFlight[sn.ID] = true
				}
			} else {
				// There is nothing to read yet, but the session is known:
				// remembering that keeps the search off every pass.
				s.statsAt[sn.ID] = now
			}
		}

		if at, ok := s.treesAt[sn.PID]; !ok || now.Sub(at) >= statsInterval {
			s.treesAt[sn.PID] = now
			if tree, ok := s.deps.Procs.Tree(sn.PID); ok {
				s.trees[sn.PID] = tree
			} else {
				delete(s.trees, sn.PID)
			}
		}
	}
	for id := range s.statsAt {
		if liveID[id] || s.find(id) != nil {
			continue
		}
		delete(s.statsAt, id)
		delete(s.stats, id)
		s.statsForget = append(s.statsForget, id)
	}
	s.flushStatsForget()
	for pid := range s.treesAt {
		if livePID[pid] {
			continue
		}
		delete(s.treesAt, pid)
		delete(s.trees, pid)
	}
}

// flushStatsForget tells the worker about the sessions whose readers it
// can drop, keeping whatever did not fit in the queue for a later pass so
// a busy worker never turns into a reader that is never released.
func (s *Supervisor) flushStatsForget() {
	kept := s.statsForget[:0]
	for _, id := range s.statsForget {
		if !s.postStats(statsRequest{id: id, forget: true}) {
			kept = append(kept, id)
		}
	}
	s.statsForget = kept
}

// EmptyReason is the reason given in the activity log when the babysitting
// of a session ends because nothing was ever said in it.
const EmptyReason = "no saved conversation"

// endEmpty ends the babysitting of a session that closed before anything
// was said in it, and says so. It is an automatic action, so it is written
// down with its reason like every other one.
func (s *Supervisor) endEmpty(id, label string) bool {
	if s.find(id) == nil {
		return false
	}
	s.removeWatch(id)
	delete(s.absent, id)
	delete(s.backoffUntil, id)
	s.logAuto(label, EmptyReason, label+" ended before anything was said in it, so there is nothing to bring back.")
	return true
}

// ArchivedReason is the reason given in the activity log when the
// babysitting of a session ends because it was archived in Claude Desktop.
const ArchivedReason = "archived in Claude Desktop"

// endArchived ends the babysitting of id, which was archived in Claude
// Desktop and so was meant to go, and says so in Activity. It reports
// whether there was a watch to end.
func (s *Supervisor) endArchived(id, label string) bool {
	if s.find(id) == nil {
		return false
	}
	s.removeWatch(id)
	delete(s.absent, id)
	delete(s.backoffUntil, id)
	s.logAuto(label, ArchivedReason, label+" was archived in Claude Desktop, so it is no longer babysat.")
	return true
}

// DeletedReason is the reason given in the activity log when the
// babysitting of a session ends because it was deleted in Claude Desktop.
const DeletedReason = "deleted in Claude Desktop"

// inDesktop reports whether w was babysat in Claude Desktop and was still
// there when it went away: one carried on in another app since, or by a
// background copy, is not Desktop's to end.
func (s *Supervisor) inDesktop(w state.Watch) bool {
	return w.OriginHost == claude.HostDesktop && w.PromiseState == "inplace" && s.hostOf(w) == claude.HostDesktop
}

// deletedInDesktop reports whether w is a session still carried by Claude
// Desktop that was deleted there.
func (s *Supervisor) deletedInDesktop(w state.Watch) bool {
	return s.inDesktop(w) && claude.DesktopDeleted(s.deps.DesktopSessionsDir, w.SessionID)
}

// endDeleted ends the babysitting of id, which was deleted in Claude
// Desktop and so was meant to go, and says so in Activity. It reports
// whether there was a watch to end.
func (s *Supervisor) endDeleted(id, label string) bool {
	if s.find(id) == nil {
		return false
	}
	s.removeWatch(id)
	delete(s.absent, id)
	delete(s.backoffUntil, id)
	s.logAuto(label, DeletedReason, label+" was deleted in Claude Desktop, so it is no longer babysat.")
	return true
}

// legacyEmptyPause is the reason an earlier version paused a watch with
// when its session had no saved conversation, which asked for a Try again
// that could never work.
const legacyEmptyPause = "transcript missing"

// settleLegacyPauses deals with the watches an earlier version paused that
// way. One whose session is still running nowhere with nothing saved ends
// as it would today; any other is watched again, since what paused it is no
// longer so. Only a real snapshot is judged, never one taken before the
// session files were first read.
func (s *Supervisor) settleLegacyPauses(snap observe.Snapshot) bool {
	if snap.At.IsZero() {
		return false
	}
	changed := false
	for _, w := range append([]state.Watch(nil), s.st.Watches...) {
		if !w.Paused || w.PauseReason != legacyEmptyPause {
			continue
		}
		label := sessionLabel(w.Name, w.SessionID)
		live := len(snap.All(w.SessionID)) > 0
		if !live {
			switch s.deps.transcriptSaved(w.Cwd, w.SessionID) {
			case savedNone:
				changed = s.endEmpty(w.SessionID, label) || changed
				continue
			case savedUnknown:
				// Settled on a later pass, once the look can be finished.
				continue
			}
		}
		cur := s.find(w.SessionID)
		if cur == nil {
			continue
		}
		cur.Paused = false
		cur.PauseReason = ""
		cur.Failures = nil
		s.absent[w.SessionID] = 0
		delete(s.backoffUntil, w.SessionID)
		reason := "a saved conversation is there now"
		if live {
			reason = "the session is running again"
		}
		s.logAuto(label, reason, "babysitting it again")
		changed = true
	}
	return changed
}

// newWatch promises a session stays exactly where it is right now.
// HasSavedOptions records whether the session has already been started in
// the background once, because a session that has will ignore any flag
// passed to a later resume.
func newWatch(sn claude.Session, now time.Time) state.Watch {
	return state.Watch{
		SessionID:           sn.ID,
		ShortID:             sn.ShortID,
		Name:                sn.Name,
		Cwd:                 sn.Cwd,
		OriginHost:          sn.Host,
		OriginRemoteControl: sn.RemoteControl,
		HasSavedOptions:     sn.Host == claude.HostBackground,
		WatchedSince:        now,
		PromiseState:        "inplace",
	}
}

// remoteControlClauseOf picks the sentence about Remote Control out of a
// resume result, so an automatic log entry can repeat it without having to
// work the answer out a second time.
func remoteControlClauseOf(msg string) string {
	if i := strings.Index(msg, "Remote Control"); i >= 0 {
		return msg[i:]
	}
	return ""
}

// withinWindow drops failure times that have fallen out of the window the
// pause rule counts over, so a watch that has struggled for hours does not
// carry a list that only grows.
func withinWindow(failures []time.Time, now time.Time) []time.Time {
	kept := make([]time.Time, 0, len(failures)+1)
	for _, f := range failures {
		if now.Sub(f) <= FailureWindow {
			kept = append(kept, f)
		}
	}
	return kept
}

// listOf renders short ids for a sentence, or a placeholder when there are
// none.
func listOf(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}
	return strings.Join(ids, ", ")
}

// knownCause is the cause worked out for id the moment it went missing, or
// the plain fact that its process exited.
func (s *Supervisor) knownCause(id string) string {
	if reason := s.causes[id]; reason != "" {
		return reason
	}
	return unknownExit
}

// retireWindow is how long after the CLI daemon stopped an idle background
// session its log line still explains the session's exit.
const retireWindow = 5 * time.Minute

// exitReason is the reason Activity gives for bringing a session back: the
// CLI daemon stopping it after it sat idle, when its log says so; else, for
// a session that went away in the background within retireWindow on an
// older Claude Code than the one installed, that update, unless it was
// stopped for freezing or went down with the computer; else the cause
// worked out the moment the session went missing; else the plain fact that
// the process running it exited. A retire line
// counts only when it is recent and newer than the session's last rescue,
// lastResume: an older one explained an exit that was already dealt with.
func (s *Supervisor) exitReason(id, short string, lastResume time.Time) string {
	if s.deps.DaemonLog != "" {
		now := s.deps.Now()
		from := now.Add(-retireWindow)
		if lastResume.After(from) {
			from = lastResume
		}
		for _, sh := range []string{strings.ToLower(short), strings.ToLower(shortOf(id))} {
			if idle, ok := claude.Retired(s.deps.DaemonLog, sh, from, now); ok {
				return "Claude Code stopped it after " + idleWords(idle) + " idle"
			}
		}
	}
	if w := s.find(id); w != nil {
		if was, now, ok := s.outdatedBy(*w, s.installedKnown(id)); ok {
			return updateWords(was, now)
		}
	}
	return s.knownCause(id)
}

// daemonBusy reports whether the CLI daemon's log says it is, right now,
// still stopping the job of w's session, under the short id the watch
// knows or the session's own, or has only just started.
func (s *Supervisor) daemonBusy(w state.Watch) bool {
	if s.deps.DaemonLog == "" {
		return false
	}
	now := s.deps.Now()
	for _, sh := range []string{strings.ToLower(w.ShortID), strings.ToLower(shortOf(w.SessionID))} {
		if claude.DaemonBusy(s.deps.DaemonLog, sh, now) {
			return true
		}
	}
	return false
}

// idleWords says a duration the way a person would: whole hours as hours,
// otherwise whole minutes, and anything shorter as under a minute.
func idleWords(d time.Duration) string {
	plural := func(n int64, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return fmt.Sprintf("%d %ss", n, unit)
	}
	if d >= time.Hour && d%time.Hour == 0 {
		return plural(int64(d/time.Hour), "hour")
	}
	if d >= time.Minute {
		return plural(int64(d/time.Minute), "minute")
	}
	return "under a minute"
}
