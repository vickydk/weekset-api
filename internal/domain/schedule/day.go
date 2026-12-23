package schedule

import "time"

// Zone loads the center's timezone. An unknown name falls back to UTC.
func Zone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// LocalDay is the calendar date of an instant in the center's timezone.
func LocalDay(at time.Time, loc *time.Location) string {
	return at.In(loc).Format(time.DateOnly)
}

// DayBounds is the start of the local day that holds at, and the start of the next one.
func DayBounds(at time.Time, loc *time.Location) (from, to time.Time) {
	local := at.In(loc)
	from = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	return from, from.AddDate(0, 0, 1)
}
