package scheduleuc

import (
	"context"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// WriteLog stores one note and its sets for a confirmed session and completes
// it. An edit passes seen, the updated_at of the log it started from.
func (s *Service) WriteLog(ctx context.Context, userID, bookingID, note string, sets []port.SessionSet, seen time.Time, headers membership.Headers) (port.SessionLog, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return port.SessionLog{}, err
	}
	if scope.Role != membership.RoleTrainer {
		return port.SessionLog{}, user.ErrNotFound
	}
	booking, err := s.Schedule.FindBooking(ctx, scope.FitnessCenterID, bookingID)
	if err != nil || booking.TrainerUserID != scope.UserID {
		return port.SessionLog{}, user.ErrNotFound
	}
	if booking.CoverFor != "" && !seen.IsZero() && !s.coverOpen(booking) {
		return port.SessionLog{}, user.ErrNotFound
	}
	sets, err = cleanSets(sets)
	if err != nil {
		return port.SessionLog{}, err
	}
	log := port.SessionLog{
		ID: newID(), BookingID: bookingID, FitnessCenterID: scope.FitnessCenterID,
		Note: note, UpdatedAt: time.Now().UTC(), Sets: sets,
	}
	if err := s.Schedule.SaveLog(ctx, log, seen); err != nil {
		return port.SessionLog{}, err
	}
	return s.Schedule.FindLog(ctx, scope.FitnessCenterID, bookingID)
}

// ReadLog returns the log to the trainer who wrote it, the client who trained,
// and the client's own trainer when another one covered. A cover trainer reads
// it until the cover ends.
func (s *Service) ReadLog(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.SessionLog, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return port.SessionLog{}, err
	}
	booking, err := s.Schedule.FindBooking(ctx, scope.FitnessCenterID, bookingID)
	if err != nil {
		return port.SessionLog{}, user.ErrNotFound
	}
	switch scope.Role {
	case membership.RoleTrainer:
		covers := booking.TrainerUserID == scope.UserID && booking.CoverFor != ""
		theirs := booking.TrainerUserID == scope.UserID || booking.CoverFor == scope.UserID
		if !theirs || covers && !s.coverOpen(booking) {
			return port.SessionLog{}, user.ErrNotFound
		}
	case membership.RoleClient:
		if booking.ClientUserID != scope.UserID {
			return port.SessionLog{}, user.ErrNotFound
		}
	default:
		return port.SessionLog{}, user.ErrNotFound
	}
	return s.Schedule.FindLog(ctx, scope.FitnessCenterID, bookingID)
}
