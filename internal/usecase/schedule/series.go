package scheduleuc

import (
	"context"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Repeat books the same hour for eight weeks. Skip and move change one date.
func (s *Service) Repeat(ctx context.Context, userID string, start, end time.Time, headers membership.Headers) (string, error) {
	if !end.After(start) {
		return "", &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
	}
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return "", err
	}
	if scope.Role != membership.RoleClient {
		return "", &membership.AccessError{Code: membership.CodeForbidden, Message: "forbidden"}
	}
	trainerID, branchID, err := s.Schedule.AssignedTrainer(ctx, scope.FitnessCenterID, scope.UserID)
	if err != nil {
		return "", user.ErrNotFound
	}
	zone, err := s.Schedule.CenterZone(ctx, scope.FitnessCenterID)
	if err != nil {
		return "", err
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		loc = time.UTC
	}
	first := start.In(loc)
	duration := end.Sub(start)
	dates := schedule.ExpandWeekly(first)
	seriesID := newID()
	bookings := make([]port.Booking, 0, len(dates))
	for _, at := range dates {
		bookings = append(bookings, port.Booking{
			ID: newID(), FitnessCenterID: scope.FitnessCenterID, BranchID: branchID,
			TrainerUserID: trainerID, ClientUserID: scope.UserID, SeriesID: seriesID,
			StartsAt: at.UTC(), EndsAt: at.Add(duration).UTC(), Status: string(schedule.StatusRequested),
		})
	}
	series := port.Series{
		ID: seriesID, FitnessCenterID: scope.FitnessCenterID, BranchID: branchID,
		TrainerUserID: trainerID, ClientUserID: scope.UserID,
		Weekday: int(first.Weekday()), LocalStart: first.Format("15:04"), LocalEnd: end.In(loc).Format("15:04"),
		StartsOn: first.Format("2006-01-02"),
	}
	if err := s.hoursCover(ctx, scope.FitnessCenterID, trainerID, bookings, loc); err != nil {
		return "", err
	}
	if err := s.Schedule.SaveSeries(ctx, series, bookings); err != nil {
		return "", err
	}
	s.tellOther(ctx, scope, bookings[0], "series_requested")
	return seriesID, nil
}

func (s *Service) hoursCover(ctx context.Context, centerID, trainerID string, bookings []port.Booking, loc *time.Location) error {
	rules, err := s.Schedule.ListRules(ctx, centerID, trainerID)
	if err != nil {
		return err
	}
	parsed := make([]schedule.TemplateWindow, 0, len(rules))
	for _, rule := range rules {
		start, err := schedule.ParseClock(rule.LocalStart)
		if err != nil {
			continue
		}
		end, err := schedule.ParseClock(rule.LocalEnd)
		if err != nil {
			continue
		}
		parsed = append(parsed, schedule.TemplateWindow{Weekday: rule.Weekday, StartMin: start, EndMin: end})
	}
	from := bookings[0].StartsAt
	to := bookings[len(bookings)-1].EndsAt
	exceptions, err := s.Schedule.ListExceptions(ctx, centerID, trainerID, from, to)
	if err != nil {
		return err
	}
	held, err := s.Schedule.ListHeld(ctx, centerID, trainerID, from, to)
	if err != nil {
		return err
	}
	blocks := make([]schedule.Interval, 0, len(exceptions))
	for _, exception := range exceptions {
		blocks = append(blocks, schedule.Interval{Start: exception.StartsAt, End: exception.EndsAt})
	}
	booked := make([]schedule.Interval, 0, len(held))
	for _, hour := range held {
		booked = append(booked, schedule.Interval{Start: hour.StartsAt, End: hour.EndsAt, Status: schedule.StatusConfirmed})
	}
	open, _ := schedule.ExpandHours(parsed, blocks, booked, from, to.Add(time.Second), loc)
	for _, booking := range bookings {
		matched := false
		for _, window := range open {
			if window.Start.Equal(booking.StartsAt) && window.End.Equal(booking.EndsAt) {
				matched = true
			}
		}
		if !matched {
			return &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
		}
	}
	return nil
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
	if err := s.Schedule.ChangeStatus(ctx, scope.FitnessCenterID, target.ID, schedule.Open, schedule.StatusCancelled); err != nil {
		return refuse(err, schedule.ErrCannotCancel)
	}
	s.tellOther(ctx, scope, target, string(schedule.StatusCancelled))
	return s.Schedule.SaveSeriesSkip(ctx, scope.FitnessCenterID, target.BranchID, seriesID, occurrence)
}

// Move changes one date to another hour. The other weeks stay put.
func (s *Service) Move(ctx context.Context, userID, seriesID, occurrence string, start, end time.Time, headers membership.Headers) error {
	scope, err := s.clientSeries(ctx, userID, seriesID, headers)
	if err != nil {
		return err
	}
	if !end.After(start) {
		return &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
	}
	target, err := s.occurrence(ctx, scope.FitnessCenterID, seriesID, occurrence)
	if err != nil {
		return err
	}
	if err := s.Schedule.MoveBooking(ctx, scope.FitnessCenterID, target.ID, start.UTC(), end.UTC()); err != nil {
		return refuse(err, schedule.ErrCannotMove)
	}
	s.tellOther(ctx, scope, target, "moved")
	return nil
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
