package scheduleuc

import (
	"context"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

const (
	historyDefault = 20
	historyMax     = 50
)

// HistoryPage is finished sessions, newest first. NextBefore is zero on the last page.
type HistoryPage struct {
	Bookings   []port.Booking
	NextBefore time.Time
}

// History lists finished sessions before an instant. A client reads their own.
// A trainer names one assigned client and reads the sessions they trained.
func (s *Service) History(ctx context.Context, userID, clientID string, before time.Time, limit int, headers membership.Headers) (HistoryPage, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return HistoryPage{}, err
	}
	trainerID := ""
	switch scope.Role {
	case membership.RoleClient:
		if clientID != "" && clientID != scope.UserID {
			return HistoryPage{}, user.ErrNotFound
		}
		clientID = scope.UserID
	case membership.RoleTrainer:
		if err := s.assigned(ctx, scope, clientID); err != nil {
			return HistoryPage{}, err
		}
		trainerID = scope.UserID
	default:
		return HistoryPage{}, user.ErrNotFound
	}
	if limit < 1 {
		limit = historyDefault
	}
	if limit > historyMax {
		limit = historyMax
	}
	rows, err := s.Schedule.ListCompleted(ctx, scope.FitnessCenterID, clientID, trainerID, before, limit+1)
	if err != nil {
		return HistoryPage{}, err
	}
	page := HistoryPage{Bookings: rows}
	if len(rows) > limit {
		page.Bookings = rows[:limit]
		page.NextBefore = page.Bookings[limit-1].StartsAt
	}
	return page, nil
}

// assigned is not found unless this trainer trains the client.
func (s *Service) assigned(ctx context.Context, scope membership.Scope, clientID string) error {
	clients, err := s.Schedule.AssignedClients(ctx, scope.FitnessCenterID, scope.UserID)
	if err != nil {
		return err
	}
	for _, client := range clients {
		if client.UserID == clientID {
			return nil
		}
	}
	return user.ErrNotFound
}
