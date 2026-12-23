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
		err := s.Schedule.ChangeStatus(ctx, scope.FitnessCenterID, bookingID, []schedule.Status{schedule.StatusRequested}, next)
		if err != nil {
			return port.Booking{}, refuse(err, schedule.ErrNotWaiting)
		}
		booking.Status = status
		s.tellOther(ctx, scope, booking, status)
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
	if scope.Role != membership.RoleTrainer || len(rows) == 0 || rows[0].TrainerUserID != scope.UserID {
		return 0, user.ErrNotFound
	}
	changed, err := s.Schedule.ChangeSeriesStatus(ctx, scope.FitnessCenterID, seriesID, schedule.StatusRequested, next)
	if err != nil {
		return 0, err
	}
	if changed == 0 {
		return 0, schedule.ErrNotWaiting
	}
	first := rows[0]
	for _, row := range rows {
		if row.Status == string(schedule.StatusRequested) {
			first = row
			break
		}
	}
	s.tellOther(ctx, scope, first, "series_"+status)
	return changed, nil
}

// refuse turns a lost race into the message for the action that lost it.
func refuse(err, refused error) error {
	if errors.Is(err, schedule.ErrStatusChanged) {
		return refused
	}
	return err
}

// tellOther leaves an in-app update for the person who did not act. A failed
// update does not undo the change.
func (s *Service) tellOther(ctx context.Context, scope membership.Scope, booking port.Booking, kind string) {
	to := booking.ClientUserID
	if scope.UserID == booking.ClientUserID {
		to = booking.TrainerUserID
	}
	_ = s.Schedule.AddNotification(ctx, port.Notification{
		ID: newID(), FitnessCenterID: scope.FitnessCenterID, UserID: to, Kind: kind, BookingID: booking.ID,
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
