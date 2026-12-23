package scheduleuc

import (
	"context"
	"errors"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Decide confirms, declines, or cancels one booking. Decline and cancel release
// the hour. Confirm keeps it. The trainer's policy and the server's clock decide
// whether a cancel is late.
func (s *Service) Decide(ctx context.Context, userID, bookingID, status string, headers membership.Headers) (port.Booking, error) {
	scope, booking, err := s.party(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	next := schedule.Status(status)
	switch next {
	case schedule.StatusConfirmed, schedule.StatusDeclined:
		if scope.Role != membership.RoleTrainer {
			return port.Booking{}, user.ErrNotFound
		}
		err := s.Schedule.Atomic(ctx, func(ctx context.Context) error {
			err := s.Schedule.ChangeStatus(ctx, scope.FitnessCenterID, bookingID, []schedule.Status{schedule.StatusRequested}, next)
			if err != nil {
				return refuse(err, schedule.ErrNotWaiting)
			}
			return s.tellOther(ctx, scope, booking, status)
		})
		if err != nil {
			return port.Booking{}, err
		}
		booking.Status = status
		return booking, nil
	case schedule.StatusCancelled:
		return s.cancel(ctx, scope, booking)
	default:
		return port.Booking{}, &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
	}
}

// DecideSeries confirms or declines every waiting date of a fixed week.
func (s *Service) DecideSeries(ctx context.Context, userID, seriesID, status string, headers membership.Headers) (int, error) {
	next := schedule.Status(status)
	if next != schedule.StatusConfirmed && next != schedule.StatusDeclined {
		return 0, &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
	}
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return 0, err
	}
	rows, err := s.Schedule.SeriesBookings(ctx, scope.FitnessCenterID, seriesID)
	if err != nil {
		return 0, err
	}
	// Every waiting date belongs to the client's trainer of now. An older date
	// can belong to one who left.
	var first *port.Booking
	theirs := false
	for i, row := range rows {
		theirs = theirs || row.TrainerUserID == scope.UserID
		if first == nil && row.TrainerUserID == scope.UserID && row.Status == string(schedule.StatusRequested) {
			first = &rows[i]
		}
	}
	if scope.Role != membership.RoleTrainer || !theirs {
		return 0, user.ErrNotFound
	}
	if first == nil {
		return 0, schedule.ErrNotWaiting
	}
	changed := 0
	err = s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		changed, err = s.Schedule.ChangeSeriesStatus(ctx, scope.FitnessCenterID, seriesID, schedule.StatusRequested, next)
		if err != nil {
			return err
		}
		if changed == 0 {
			return schedule.ErrNotWaiting
		}
		return s.tellOther(ctx, scope, *first, "series_"+status)
	})
	return changed, err
}

// refuse turns a lost race into the message for the action that lost it.
func refuse(err, refused error) error {
	if errors.Is(err, schedule.ErrStatusChanged) {
		return refused
	}
	return err
}

// tellOther leaves an in-app update for the person who did not act. The caller
// runs it in the transaction of the change, so both happen or neither does.
func (s *Service) tellOther(ctx context.Context, scope membership.Scope, booking port.Booking, kind string) error {
	to := booking.ClientUserID
	if scope.UserID == booking.ClientUserID {
		to = booking.TrainerUserID
	}
	return s.tell(ctx, scope.FitnessCenterID, to, booking.ID, kind)
}

func (s *Service) tell(ctx context.Context, centerID, userID, bookingID, kind string) error {
	return s.Schedule.AddNotification(ctx, port.Notification{
		ID: newID(), FitnessCenterID: centerID, UserID: userID, Kind: kind, BookingID: bookingID,
	})
}

// Timetable is who trains when. It has no note, sets, reps, or load.
func (s *Service) Timetable(ctx context.Context, userID string, from, to time.Time, headers membership.Headers) ([]port.Booking, error) {
	if !to.After(from) || to.Sub(from) > maxRange {
		return nil, &membership.AccessError{Code: membership.CodeValidation, Message: "check the hours"}
	}
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return nil, err
	}
	if scope.Role != membership.RoleManager && scope.Role != membership.RoleCenterAdmin {
		return nil, &membership.AccessError{Code: membership.CodeForbidden, Message: "forbidden"}
	}
	rows, err := s.Schedule.ListBookings(ctx, scope.FitnessCenterID, "", "", from, to)
	if err != nil {
		return nil, err
	}
	if scope.Role != membership.RoleManager {
		return rows, nil
	}
	kept := []port.Booking{}
	for _, row := range rows {
		if row.BranchID == scope.BranchID {
			kept = append(kept, row)
		}
	}
	return kept, nil
}
