package schedule

import (
	"errors"
	"time"
)

// CoverAccess is how long after the session a cover trainer can still open it.
const CoverAccess = 24 * time.Hour

var (
	// ErrNotCovered is an answer about a cover trainer that no longer applies.
	ErrNotCovered = errors.New("this session has no cover trainer")
	// ErrHasSessions is a trainer who cannot be removed yet.
	ErrHasSessions = errors.New("this trainer still has sessions")
	// ErrChoiceMissing is a client nobody decided about.
	ErrChoiceMissing = errors.New("choose what happens to every client")
)

// CoverOpen reports whether a cover trainer can still open the session: until a
// day after it, and not once it is cancelled.
func CoverOpen(status Status, end, now time.Time) bool {
	if status == StatusCancelled || status == StatusLateCancelled {
		return false
	}
	return !now.After(end.Add(CoverAccess))
}

// CoverReads reports whether a cover trainer may read the goal, the limits and
// the last session. No answer means no.
func CoverReads(consent *bool, status Status, end, now time.Time) bool {
	return consent != nil && *consent && CoverOpen(status, end, now)
}
