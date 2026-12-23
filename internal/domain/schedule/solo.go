package schedule

import (
	"errors"
	"time"
)

// SoloAhead is how many days of solo plans the client sees.
const SoloAhead = 14

var (
	// ErrSoloLogged is a plan the client already has a result for.
	ErrSoloLogged = errors.New("client already logged this day")
	// ErrSoloClosed is a result that can no longer change.
	ErrSoloClosed = errors.New("this day can no longer be changed")
)

// SoloOpen reports whether the client can still write the result. The day after
// the plan is the last one, in the center's days.
func SoloOpen(planDate string, now time.Time, loc *time.Location) bool {
	day, err := time.ParseInLocation(time.DateOnly, planDate, loc)
	return err == nil && now.Before(time.Date(day.Year(), day.Month(), day.Day()+2, 0, 0, 0, 0, loc))
}
