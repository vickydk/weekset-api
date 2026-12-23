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

// move changes a session that still waits for its first answer at once. For a
// confirmed session it asks the trainer, and the old hour stays booked. After
// the cut-off a move would be a way around a late cancel, so it is refused.
func (s *Service) move(ctx context.Context, scope membership.Scope, booking port.Booking, start, end time.Time) error {
	if !end.After(start) || !start.After(s.now()) {
		return invalid("check the hours")
	}
	outcome, err := booking.Rule.Cancel(schedule.Status(booking.Status), false, booking.StartsAt, s.now())
	if err != nil {
		return schedule.ErrCannotMove
	}
	if outcome.Status == schedule.StatusLateCancelled {
		return schedule.ErrMoveLate
	}
	if booking.CoverFor != "" {
		return schedule.ErrCannotMove
	}
	if booking.Move != nil {
		return schedule.ErrMoveWaiting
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
	deadline := booking.Rule.MoveDeadline(booking.StartsAt, start)
	asks := booking.Status == string(schedule.StatusConfirmed)
	if asks && !deadline.After(s.now()) {
		return schedule.ErrMoveLate
	}
	return s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		if asks {
			err := s.Schedule.AskMove(ctx, scope.FitnessCenterID, booking.ID, start.UTC(), end.UTC(), deadline.UTC())
			if err != nil {
				return refuse(err, schedule.ErrCannotMove)
			}
			return s.tellOther(ctx, scope, booking, "move_requested")
		}
		if err := s.Schedule.MoveBooking(ctx, scope.FitnessCenterID, booking.ID, start.UTC(), end.UTC()); err != nil {
			return refuse(err, schedule.ErrCannotMove)
		}
		return s.tellOther(ctx, scope, booking, "moved")
	})
}

// ConfirmMove is the trainer's yes to a new hour. After the deadline it is
// refused, and the old session stays.
func (s *Service) ConfirmMove(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error) {
	return s.endMove(ctx, userID, bookingID, headers, s.trained, s.Schedule.ConfirmMove, "move_confirmed")
}

// DeclineMove is the trainer's no. The old session stays.
func (s *Service) DeclineMove(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error) {
	return s.endMove(ctx, userID, bookingID, headers, s.trained, s.Schedule.DropMove, "move_declined")
}

// DropMove is the client who takes the request back.
func (s *Service) DropMove(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error) {
	return s.endMove(ctx, userID, bookingID, headers, s.owned, s.Schedule.DropMove, "move_dropped")
}

type findOwn func(ctx context.Context, userID, bookingID string, headers membership.Headers) (membership.Scope, port.Booking, error)

func (s *Service) endMove(ctx context.Context, userID, bookingID string, headers membership.Headers, find findOwn, change func(ctx context.Context, centerID, bookingID string) error, kind string) (port.Booking, error) {
	scope, booking, err := find(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	err = s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		if err := change(ctx, scope.FitnessCenterID, bookingID); err != nil {
			return refuse(err, schedule.ErrMoveClosed)
		}
		return s.tellOther(ctx, scope, booking, kind)
	})
	if err != nil {
		return port.Booking{}, err
	}
	return s.Schedule.FindBooking(ctx, scope.FitnessCenterID, bookingID)
}

func (s *Service) owned(ctx context.Context, userID, bookingID string, headers membership.Headers) (membership.Scope, port.Booking, error) {
	scope, booking, err := s.party(ctx, userID, bookingID, headers)
	if err == nil && scope.Role != membership.RoleClient {
		err = user.ErrNotFound
	}
	return scope, booking, err
}
