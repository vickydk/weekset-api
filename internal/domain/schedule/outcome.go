package schedule

import (
	"errors"
	"time"
)

const (
	StatusLateCancelled Status = "late_cancelled"
	StatusNoShow        Status = "no_show"
)

var (
	ErrNotStarted  = errors.New("session has not started")
	ErrCannotWaive = errors.New("session does not count")
)

// Policy is a trainer's rule for sessions that did not happen.
type Policy struct {
	CutoffHours      int
	LateCancelCounts bool
	NoShowCounts     bool
}

// MaxCutoffHours is one week.
const MaxCutoffHours = 168

// DefaultPolicy applies until the trainer saves their own.
var DefaultPolicy = Policy{CutoffHours: 12, LateCancelCounts: true, NoShowCounts: true}

// Outcome is how one session ended. Counts is stored with it, so a later
// change of the policy does not rewrite an old session.
type Outcome struct {
	Status Status
	Counts bool
}

// Cancel decides what a cancel becomes. A trainer's cancel never counts, and
// neither does a request nobody confirmed. A client may cancel in time up to
// and including the cut-off. After the start it is no longer a cancel.
func (p Policy) Cancel(status Status, byTrainer bool, start, now time.Time) (Outcome, error) {
	if !HoldsSlot(status) {
		return Outcome{}, ErrCannotCancel
	}
	if byTrainer || status == StatusRequested {
		return Outcome{Status: StatusCancelled}, nil
	}
	if !now.Before(start) {
		return Outcome{}, ErrCannotCancel
	}
	if now.After(p.Cutoff(start)) {
		return Outcome{Status: StatusLateCancelled, Counts: p.LateCancelCounts}, nil
	}
	return Outcome{Status: StatusCancelled}, nil
}

// Cutoff is the last moment a cancel or a move is in time.
func (p Policy) Cutoff(start time.Time) time.Time {
	return start.Add(-time.Duration(p.CutoffHours) * time.Hour)
}

// MoveDeadline is when a request to move a confirmed session ends: at the old
// session's cut-off, or at the new hour when that comes first.
func (p Policy) MoveDeadline(oldStart, newStart time.Time) time.Time {
	if cutoff := p.Cutoff(oldStart); cutoff.Before(newStart) {
		return cutoff
	}
	return newStart
}

// NoShow is allowed for a confirmed session from its start.
func (p Policy) NoShow(status Status, start, now time.Time) (Outcome, error) {
	if status != StatusConfirmed {
		return Outcome{}, ErrNotConfirmed
	}
	if now.Before(start) {
		return Outcome{}, ErrNotStarted
	}
	return Outcome{Status: StatusNoShow, Counts: p.NoShowCounts}, nil
}
