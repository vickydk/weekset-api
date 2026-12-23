package scheduleuc

import (
	"context"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Coming records that the client will be there. A second call changes nothing.
func (s *Service) Coming(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error) {
	scope, booking, err := s.owned(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	if booking.Status != string(schedule.StatusConfirmed) {
		return port.Booking{}, schedule.ErrNotConfirmed
	}
	if !booking.StartsAt.After(s.now()) {
		return port.Booking{}, schedule.ErrStarted
	}
	if err := s.Schedule.SetComing(ctx, scope.FitnessCenterID, bookingID, s.now()); err != nil {
		return port.Booking{}, refuse(err, schedule.ErrNotConfirmed)
	}
	return s.Schedule.FindBooking(ctx, scope.FitnessCenterID, bookingID)
}

// MoveOne asks for another open hour for one session.
func (s *Service) MoveOne(ctx context.Context, userID, bookingID string, start, end time.Time, headers membership.Headers) (port.Booking, error) {
	scope, booking, err := s.owned(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	if err := s.move(ctx, scope, booking, start, end); err != nil {
		return port.Booking{}, err
	}
	return s.Schedule.FindBooking(ctx, scope.FitnessCenterID, bookingID)
}

// move puts the session at a new open hour, and the trainer confirms it again.
// After the cut-off a move would be a way around a late cancel, so it is refused.
func (s *Service) move(ctx context.Context, scope membership.Scope, booking port.Booking, start, end time.Time) error {
	if !end.After(start) || !start.After(s.now()) {
		return invalid("check the hours")
	}
	policy, err := s.policyOf(ctx, scope.FitnessCenterID, booking.TrainerUserID)
	if err != nil {
		return err
	}
	outcome, err := policy.Cancel(schedule.Status(booking.Status), false, booking.StartsAt, s.now())
	if err != nil {
		return schedule.ErrCannotMove
	}
	if outcome.Status == schedule.StatusLateCancelled {
		return schedule.ErrMoveLate
	}
	held, err := s.Schedule.ListHeld(ctx, scope.FitnessCenterID, booking.TrainerUserID, start, end)
	if err != nil {
		return err
	}
	for _, hour := range held {
		if !hour.StartsAt.Equal(booking.StartsAt) {
			return schedule.ErrHourBooked
		}
	}
	open, err := s.expand(ctx, scope.FitnessCenterID, booking.TrainerUserID, start, end, false)
	if err != nil {
		return err
	}
	matched := false
	for _, window := range open.Windows {
		matched = matched || window.Start.Equal(start) && window.End.Equal(end)
	}
	if !matched {
		return invalid("check the hours")
	}
	if err := s.Schedule.MoveBooking(ctx, scope.FitnessCenterID, booking.ID, start.UTC(), end.UTC()); err != nil {
		return refuse(err, schedule.ErrCannotMove)
	}
	s.tellOther(ctx, scope, booking, "moved")
	return nil
}

func (s *Service) owned(ctx context.Context, userID, bookingID string, headers membership.Headers) (membership.Scope, port.Booking, error) {
	scope, booking, err := s.party(ctx, userID, bookingID, headers)
	if err == nil && scope.Role != membership.RoleClient {
		err = user.ErrNotFound
	}
	return scope, booking, err
}
