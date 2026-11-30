package serve

import (
	"github.com/term-llm/term-llm/internal/app/serve/sessionactivity"
	"github.com/term-llm/term-llm/internal/session"
)

func (s *serveServer) projectSessionActive(sess *session.Session) *sessionactivity.ActiveTime {
	run := s.responseRuns.activeRun(sess.ID)
	var live *sessionactivity.LiveActiveTime
	if run != nil {
		run.mu.Lock()
		live = run.liveActiveLocked(sess.RunningTimedFence, sess.TurnActiveFence)
		run.mu.Unlock()
	}
	return projectActiveTime(sess.HasActiveTime, sess.ActiveMs, sess.ActiveTurns, sess.TurnStartedAt, sess.TurnActiveBaseMs, live)
}

func projectActiveTime(known bool, total, turns int64, startedAt *int64, base int64, live *sessionactivity.LiveActiveTime) *sessionactivity.ActiveTime {
	if !known && startedAt == nil && live == nil {
		return nil
	}
	return &sessionactivity.ActiveTime{TotalMs: total, Turns: turns, TurnStartedAt: startedAt, TurnBaseMs: base, Live: live}
}

func (r *responseRun) fencedLiveLocked(runningFence int64) bool {
	return runningFence != 0 && r.fencingToken == runningFence && r.status == "in_progress"
}

// Match the durable fence read with the session counters: another process may
// already have credited an orphan whose old owner is still serving Activity.
// The local flag also hides terminals that started crediting after that read.
func (r *responseRun) liveActiveLocked(runningFence, turnFence int64) *sessionactivity.LiveActiveTime {
	if !r.timed || r.crediting || !r.fencedLiveLocked(runningFence) {
		return nil
	}
	return &sessionactivity.LiveActiveTime{ActiveMs: r.activeElapsed.Milliseconds(), ActiveAsOf: r.activeAsOf, Blocked: r.blocked, BeforeTurn: runningFence < turnFence}
}
