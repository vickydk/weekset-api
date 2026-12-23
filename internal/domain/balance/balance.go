// Package balance is how many sessions a client has left. The number is the sum
// of a ledger. It holds no price and no payment.
package balance

import "errors"

// Reasons a person can enter. A session writes its own status as the reason.
const (
	ReasonOpening    = "opening"
	ReasonAdded      = "added"
	ReasonCorrection = "correction"
	ReasonWaived     = "waived"
)

// MaxEntry stops a typing mistake, such as 100 for 10.
const MaxEntry = 200

var (
	ErrStarted    = errors.New("balance is already started")
	ErrNotStarted = errors.New("balance is not started")
	ErrInvalid    = errors.New("check the sessions")
)

// Check validates an entry a trainer types. An opening may be zero or below,
// for a client who already owes a session.
func Check(reason string, delta int, note string) error {
	if delta > MaxEntry || delta < -MaxEntry {
		return ErrInvalid
	}
	switch reason {
	case ReasonOpening:
		return nil
	case ReasonAdded:
		if delta > 0 {
			return nil
		}
	case ReasonCorrection:
		if delta != 0 && note != "" {
			return nil
		}
	}
	return ErrInvalid
}
