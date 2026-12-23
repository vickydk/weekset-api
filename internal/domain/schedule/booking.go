// Package schedule is the shared week: open hours, bookings, and a fixed pattern.
package schedule

import (
	"errors"
	"time"
)

// Status is a booking status. Requested and confirmed hold the hour.
type Status string

const (
	StatusRequested Status = "requested"
	StatusConfirmed Status = "confirmed"
	StatusDeclined  Status = "declined"
	StatusCancelled Status = "cancelled"
	StatusCompleted Status = "completed"
)

// ErrHourBooked is the conflict when a trainer already holds that hour.
var ErrHourBooked = errors.New("hour is already booked")

// A session that is no longer in the state the caller saw. Each one is a
// conflict, and the app reloads.
var (
	// ErrStatusChanged is what a store returns when the row left the expected status.
	ErrStatusChanged = errors.New("session has changed")
	ErrNotWaiting    = errors.New("session is not waiting")
	ErrNotConfirmed  = errors.New("session is not confirmed")
	ErrCannotCancel  = errors.New("session cannot be cancelled")
	ErrCannotMove    = errors.New("session cannot be moved")
	ErrMoveLate      = errors.New("it is too late to move this session")
	ErrStarted       = errors.New("session has already started")
	ErrLogExists     = errors.New("log already exists")
	ErrLogChanged    = errors.New("log has changed")
	ErrMoveWaiting   = errors.New("a move is already waiting")
	ErrMoveClosed    = errors.New("this move is no longer waiting")
	ErrNoFreeDates   = errors.New("no date is free")
)

// Open are the statuses that can still be cancelled or moved.
var Open = []Status{StatusRequested, StatusConfirmed}

// Why a date of a fixed week was not saved.
const (
	ClashNotOpen = "not_open"
	ClashBooked  = "already_booked"
)

// SeriesWeeks is how many concrete dates a fixed week generates.
const SeriesWeeks = 8

// Interval is one booking range. The end is exclusive.
type Interval struct {
	Start  time.Time
	End    time.Time
	Status Status
}

// HoldsSlot reports whether the status blocks the trainer's hour.
func HoldsSlot(status Status) bool {
	return status == StatusRequested || status == StatusConfirmed
}

// CanWriteLog allows the first log on a confirmed session and an edit of the log
// a finished one already has.
func CanWriteLog(status Status, hasLog bool) error {
	if status == StatusConfirmed || (status == StatusCompleted && hasLog) {
		return nil
	}
	return ErrNotConfirmed
}

// CheckLogVersion stops a save that would replace a log the caller has not
// read. seen is the updated_at the caller edited, and zero for a first log.
// Postgres keeps microseconds, so the rest is dropped.
func CheckLogVersion(hasLog bool, stored, seen time.Time) error {
	switch {
	case !hasLog && seen.IsZero():
		return nil
	case !hasLog:
		return ErrLogChanged
	case seen.IsZero():
		return ErrLogExists
	case !stored.Truncate(time.Microsecond).Equal(seen.Truncate(time.Microsecond)):
		return ErrLogChanged
	}
	return nil
}

// CheckOverlap rejects a requested or confirmed hour that meets one already held.
// Declined, cancelled, and completed hours stay free.
func CheckOverlap(existing []Interval, next Interval) error {
	if !HoldsSlot(next.Status) {
		return nil
	}
	for _, booked := range existing {
		if !HoldsSlot(booked.Status) {
			continue
		}
		if next.Start.Before(booked.End) && booked.Start.Before(next.End) {
			return ErrHourBooked
		}
	}
	return nil
}

// ExpandWeekly returns one instant per week for SeriesWeeks, starting at start.
func ExpandWeekly(start time.Time) []time.Time {
	dates := make([]time.Time, SeriesWeeks)
	for week := 0; week < SeriesWeeks; week++ {
		dates[week] = start.AddDate(0, 0, 7*week)
	}
	return dates
}
