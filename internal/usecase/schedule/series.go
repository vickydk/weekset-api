package scheduleuc

import (
	"context"
	"slices"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Clash is one date of a fixed week that was not saved, and why.
type Clash struct {
	StartsAt time.Time
	EndsAt   time.Time
	Reason   string
}

// FixedWeek is what Repeat saved and what it left out.
type FixedWeek struct {
	ID      string
	Booked  []port.Booking
	Clashes []Clash
}

// Repeat books the same hour for eight weeks. A date that is closed or already
// booked is left out and listed. Skip and move change one date.
func (s *Service) Repeat(ctx context.Context, userID string, start, end time.Time, headers membership.Headers) (FixedWeek, error) {
	if !end.After(start) {
		return FixedWeek{}, invalid("check the hours")
	}
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return FixedWeek{}, err
	}
	if scope.Role != membership.RoleClient {
		return FixedWeek{}, &membership.AccessError{Code: membership.CodeForbidden, Message: "forbidden"}
	}
	trainerID, branchID, err := s.Schedule.AssignedTrainer(ctx, scope.FitnessCenterID, scope.UserID)
	if err != nil {
		return FixedWeek{}, user.ErrNotFound
	}
	zone, err := s.Schedule.CenterZone(ctx, scope.FitnessCenterID)
	if err != nil {
		return FixedWeek{}, err
	}
	loc := schedule.Zone(zone)
	first := start.In(loc)
	out := FixedWeek{ID: newID(), Clashes: []Clash{}}
	bookings := []port.Booking{}
	for _, at := range schedule.ExpandWeekly(first) {
		from, to := at.UTC(), at.Add(end.Sub(start)).UTC()
		reason, err := s.clash(ctx, scope.FitnessCenterID, trainerID, from, to)
		if err != nil {
			return FixedWeek{}, err
		}
		if reason != "" {
			out.Clashes = append(out.Clashes, Clash{StartsAt: from, EndsAt: to, Reason: reason})
			continue
		}
		bookings = append(bookings, port.Booking{
			ID: newID(), FitnessCenterID: scope.FitnessCenterID, BranchID: branchID,
			TrainerUserID: trainerID, ClientUserID: scope.UserID, SeriesID: out.ID,
			StartsAt: from, EndsAt: to, Status: string(schedule.StatusRequested),
		})
	}
	if len(bookings) == 0 {
		return out, schedule.ErrNoFreeDates
	}
	err = s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		if err := s.stillTrains(ctx, scope, trainerID); err != nil {
			return err
		}
		taken, err := s.Schedule.SaveSeries(ctx, port.Series{
			ID: out.ID, FitnessCenterID: scope.FitnessCenterID, BranchID: branchID,
			TrainerUserID: trainerID, ClientUserID: scope.UserID,
			Weekday: int(first.Weekday()), LocalStart: first.Format("15:04"), LocalEnd: end.In(loc).Format("15:04"),
			StartsOn: first.Format(time.DateOnly),
		}, bookings)
		if err != nil {
			return err
		}
		for _, booking := range bookings {
			if slices.Contains(taken, booking.ID) {
				out.Clashes = append(out.Clashes, Clash{StartsAt: booking.StartsAt, EndsAt: booking.EndsAt, Reason: schedule.ClashBooked})
				continue
			}
			out.Booked = append(out.Booked, booking)
		}
		return s.tellOther(ctx, scope, out.Booked[0], "series_requested")
	})
	slices.SortFunc(out.Clashes, func(a, b Clash) int { return a.StartsAt.Compare(b.StartsAt) })
	return out, err
}

// clash is why an hour cannot be booked, and empty when it can.
func (s *Service) clash(ctx context.Context, centerID, trainerID string, start, end time.Time) (string, error) {
	held, err := s.Schedule.ListHeld(ctx, centerID, trainerID, start, end)
	if err != nil {
		return "", err
	}
	if len(held) > 0 {
		return schedule.ClashBooked, nil
	}
	open, err := s.expand(ctx, centerID, trainerID, start, end, false)
	if err != nil {
		return "", err
	}
	for _, window := range open.Windows {
		if window.Start.Equal(start) && window.End.Equal(end) {
			return "", nil
		}
	}
	return schedule.ClashNotOpen, nil
}

// Skip cancels one date. The following week stays on the pattern.
func (s *Service) Skip(ctx context.Context, userID, seriesID, occurrence string, headers membership.Headers) error {
	scope, err := s.clientSeries(ctx, userID, seriesID, headers)
	if err != nil {
		return err
	}
	target, err := s.occurrence(ctx, scope.FitnessCenterID, seriesID, occurrence)
	if err != nil {
		return err
	}
	return s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		if _, err := s.cancel(ctx, scope, target); err != nil {
			return err
		}
		return s.Schedule.SaveSeriesSkip(ctx, scope.FitnessCenterID, target.BranchID, seriesID, occurrence)
	})
}

// Move changes one date to another hour. The other weeks stay put.
func (s *Service) Move(ctx context.Context, userID, seriesID, occurrence string, start, end time.Time, headers membership.Headers) error {
	scope, err := s.clientSeries(ctx, userID, seriesID, headers)
	if err != nil {
		return err
	}
	target, err := s.occurrence(ctx, scope.FitnessCenterID, seriesID, occurrence)
	if err != nil {
		return err
	}
	return s.move(ctx, scope, target, start, end)
}

// occurrence finds the booking of a fixed week on one date. The date is the
// calendar day at the center, the one the client reads on the screen.
func (s *Service) occurrence(ctx context.Context, centerID, seriesID, day string) (port.Booking, error) {
	if _, err := time.Parse(time.DateOnly, day); err != nil {
		return port.Booking{}, &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
	}
	rows, err := s.Schedule.SeriesBookings(ctx, centerID, seriesID)
	if err != nil {
		return port.Booking{}, err
	}
	zone, err := s.Schedule.CenterZone(ctx, centerID)
	if err != nil {
		return port.Booking{}, err
	}
	loc := schedule.Zone(zone)
	for _, row := range rows {
		if schedule.LocalDay(row.StartsAt, loc) == day {
			return row, nil
		}
	}
	return port.Booking{}, user.ErrNotFound
}

func (s *Service) clientSeries(ctx context.Context, userID, seriesID string, headers membership.Headers) (membership.Scope, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return membership.Scope{}, err
	}
	if scope.Role != membership.RoleClient {
		return membership.Scope{}, &membership.AccessError{Code: membership.CodeForbidden, Message: "forbidden"}
	}
	rows, err := s.Schedule.SeriesBookings(ctx, scope.FitnessCenterID, seriesID)
	if err != nil {
		return membership.Scope{}, err
	}
	if len(rows) == 0 || rows[0].ClientUserID != scope.UserID {
		return membership.Scope{}, user.ErrNotFound
	}
	return scope, nil
}
