package serve

import (
	"context"
	"time"

	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/session"
)

// responseRunStopwatch is protected by responseRun.mu. Keep sub-millisecond
// work across folds; only the durable and browser samples use milliseconds.
type responseRunStopwatch struct {
	activeElapsed                              time.Duration
	activeAnchor                               time.Time
	activeAsOf                                 int64
	activeSeq                                  int64
	activeNow                                  func() time.Time
	timed, blocked, crediting, suspendedActive bool
	frozen                                     *session.ResponseRunActiveCheckpoint
	inheritedApprovalWaits                     int
}

func (r *responseRun) activeTimeNow() time.Time {
	if r.activeNow != nil {
		return r.activeNow()
	}
	return time.Now() // Keep the monotonic component for elapsed work.
}

func (r *responseRun) currentActive(now time.Time) time.Duration {
	if r.blocked || r.frozen != nil || r.activeAnchor.IsZero() {
		return r.activeElapsed
	}
	return r.activeElapsed + max(0, now.Sub(r.activeAnchor))
}

// foldActiveLocked changes the live sample only when the union of blockers
// changes. Redundant recovery events must not change the Activity body.
func (r *responseRun) foldActiveLocked(now time.Time) {
	if !r.timed || r.frozen != nil {
		return
	}
	blocked := r.activeBlockedLocked()
	if !r.activeAnchor.IsZero() && r.blocked == blocked {
		return
	}
	r.flushActiveLocked(now)
	r.blocked = blocked
}

func (r *responseRun) activeBlockedLocked() bool {
	if r.suspendedActive || r.inheritedApprovalWaits > 0 {
		return true
	}
	for _, event := range r.recoveryEvents {
		if interactionKindForRecoveryEvent(event) != "" {
			return true
		}
	}
	return false
}

func (r *responseRun) flushActiveLocked(now time.Time) {
	r.activeElapsed = r.currentActive(now)
	r.activeAnchor, r.activeAsOf = now, now.UnixMilli()
	r.activeSeq++
}

func (r *responseRun) freezeActiveLocked() {
	if !r.timed || r.frozen != nil {
		return
	}
	r.flushActiveLocked(r.activeTimeNow())
	r.frozen = &session.ResponseRunActiveCheckpoint{ActiveMs: r.activeElapsed.Milliseconds(), ActiveSeq: r.activeSeq}
	r.crediting = true
}

func (r *responseRun) freezeActive() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.freezeActiveLocked()
}

func (r *responseRun) activeCheckpointLocked() *session.ResponseRunActiveCheckpoint {
	if !r.timed {
		return nil
	}
	if r.frozen != nil {
		return r.frozen
	}
	// Order every sample, including consecutive sweeps without a transition.
	// Do not fold: polling must not see a different sample just from a renewal.
	r.activeSeq++
	return &session.ResponseRunActiveCheckpoint{ActiveMs: r.currentActive(r.activeTimeNow()).Milliseconds(), ActiveSeq: r.activeSeq}
}

type webRunActive struct {
	Timed               bool
	ActiveMs, ActiveSeq int64
}

func (r *responseRun) suspendActiveLocked() *webRunActive {
	if r.timed && r.frozen == nil {
		r.flushActiveLocked(r.activeTimeNow())
		r.suspendedActive, r.blocked = true, true
	}
	return &webRunActive{Timed: r.timed, ActiveMs: r.activeElapsed.Milliseconds(), ActiveSeq: r.activeSeq}
}

func (r *responseRun) resumeActiveLocked() {
	r.suspendedActive = false
	r.foldActiveLocked(r.activeTimeNow())
}

func (r *responseRun) startActiveLocked(now time.Time, checkpoint *session.ResponseRunActiveCheckpoint) {
	r.timed = checkpoint != nil
	if !r.timed {
		return
	}
	r.activeSeq = checkpoint.ActiveSeq
	r.activeElapsed = time.Duration(checkpoint.ActiveMs) * time.Millisecond
	r.foldActiveLocked(now)
}

type activeParentKey struct{}

func preserveActiveParent(ctx context.Context) context.Context {
	if parent := responseRunFromContext(ctx); parent != nil {
		return context.WithValue(ctx, activeParentKey{}, parent)
	}
	return ctx
}

// Hosted children inherit prompt transports. A prompt is recorded by the
// runtime answering it, not necessarily by the run whose tool is waiting.
// Use the tool context to pause the requester and its originating ancestors
// without publishing duplicate prompts or taking two run locks at once.
func withRunApprovalTiming(ctx, parentCtx context.Context, run *responseRun) context.Context {
	if parentCtx == nil {
		return ctx
	}
	run.activeParent = responseRunFromContext(parentCtx)
	if run.activeParent == nil {
		run.activeParent, _ = parentCtx.Value(activeParentKey{}).(*responseRun)
	}
	return core.WithInteractiveApprovalWait(ctx, func() func() {
		for current := run; current != nil; current = current.activeParent {
			current.changeInheritedApprovalWaits(1)
		}
		return func() {
			for current := run; current != nil; current = current.activeParent {
				current.changeInheritedApprovalWaits(-1)
			}
		}
	})
}

func (r *responseRun) changeInheritedApprovalWaits(delta int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inheritedApprovalWaits += delta
	r.foldActiveLocked(r.activeTimeNow())
}

func (r *responseRun) startAdmittedActive(lease session.ResponseRunLease, resumed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	checkpoint := lease.Active
	if !resumed {
		checkpoint = &session.ResponseRunActiveCheckpoint{}
	}
	r.startActiveLocked(r.activeTimeNow(), checkpoint)
}

func (a *webRunActive) checkpoint() *session.ResponseRunActiveCheckpoint {
	if a == nil || !a.Timed {
		return nil
	}
	return &session.ResponseRunActiveCheckpoint{ActiveMs: a.ActiveMs, ActiveSeq: a.ActiveSeq}
}

func renewResponseRunLease(ctx context.Context, lifecycle session.ServeResponseLifecycleStore, timing session.ResponseRunTimingStore, id, owner string, fence int64, sample *session.ResponseRunActiveCheckpoint) (session.ResponseRunLease, error) {
	if timing != nil {
		return timing.RenewTimedResponseRunLease(ctx, id, owner, fence, sample)
	}
	return lifecycle.RenewResponseRunLease(ctx, id, owner, fence)
}

type ownedResponseRun struct {
	run                 *responseRun
	responseID, ownerID string
	token               int64
	leaseExpiresAt      time.Time
	cancel              context.CancelFunc
	interactionState    session.ResponseRunInteractionState
	active              *session.ResponseRunActiveCheckpoint
}
