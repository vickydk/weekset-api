package scheduleuc

import (
	"context"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Request books one open hour as requested. A held hour returns ErrHourBooked.
func (s *Service) Request(ctx context.Context, userID string, start, end time.Time, headers membership.Headers) (port.Booking, error) {
	if !end.After(start) || !start.After(s.now()) {
		return port.Booking{}, &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
	}
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	if scope.Role != membership.RoleClient {
		return port.Booking{}, &membership.AccessError{Code: membership.CodeForbidden, Message: "forbidden"}
	}
	trainerID, branchID, err := s.Schedule.AssignedTrainer(ctx, scope.FitnessCenterID, scope.UserID)
	if err != nil {
		return port.Booking{}, user.ErrNotFound
	}
	held, err := s.Schedule.ListHeld(ctx, scope.FitnessCenterID, trainerID, start, end)
	if err != nil {
		return port.Booking{}, err
	}
	existing := make([]schedule.Interval, 0, len(held))
	for _, hour := range held {
		existing = append(existing, schedule.Interval{Start: hour.StartsAt, End: hour.EndsAt, Status: schedule.StatusConfirmed})
	}
	if err := schedule.CheckOverlap(existing, schedule.Interval{Start: start, End: end, Status: schedule.StatusRequested}); err != nil {
		return port.Booking{}, err
	}
	open, err := s.Hours(ctx, userID, start, end, "", headers)
	if err != nil {
		return port.Booking{}, err
	}
	matched := false
	for _, window := range open.Windows {
		if window.Start.Equal(start.UTC()) && window.End.Equal(end.UTC()) {
			matched = true
		}
	}
	if !matched {
		return port.Booking{}, &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
	}
	booking := port.Booking{
		ID: newID(), FitnessCenterID: scope.FitnessCenterID, BranchID: branchID,
		TrainerUserID: trainerID, ClientUserID: scope.UserID,
		StartsAt: start.UTC(), EndsAt: end.UTC(), Status: string(schedule.StatusRequested),
	}
	err = s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		if err := s.stillTrains(ctx, scope, trainerID); err != nil {
			return err
		}
		if err := s.Schedule.InsertBooking(ctx, booking); err != nil {
			return err
		}
		return s.tellOther(ctx, scope, booking, "requested")
	})
	if err != nil {
		return port.Booking{}, err
	}
	return booking, nil
}

// stillTrains reads the client's trainer again while the trainer is held, so a
// request cannot land on a trainer who is being removed.
func (s *Service) stillTrains(ctx context.Context, scope membership.Scope, trainerID string) error {
	if err := s.Schedule.HoldTrainer(ctx, trainerID); err != nil {
		return err
	}
	current, _, err := s.Schedule.AssignedTrainer(ctx, scope.FitnessCenterID, scope.UserID)
	if err != nil {
		return err
	}
	if current != trainerID {
		return user.ErrNotFound
	}
	return nil
}

// Bookings lists the caller's hours. A client sees their own. A trainer sees the hours they train.
// Booking is one of the caller's own sessions, whichever day it is on.
func (s *Service) Booking(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error) {
	_, booking, err := s.party(ctx, userID, bookingID, headers)
	return booking, err
}

func (s *Service) Bookings(ctx context.Context, userID string, from, to time.Time, headers membership.Headers) ([]port.Booking, error) {
	if !to.After(from) || to.Sub(from) > maxRange {
		return nil, &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
	}
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return nil, err
	}
	switch scope.Role {
	case membership.RoleClient:
		return s.Schedule.ListBookings(ctx, scope.FitnessCenterID, scope.UserID, "", from, to)
	case membership.RoleTrainer:
		return s.Schedule.ListBookings(ctx, scope.FitnessCenterID, "", scope.UserID, from, to)
	default:
		return nil, &membership.AccessError{Code: membership.CodeForbidden, Message: "forbidden"}
	}
}
