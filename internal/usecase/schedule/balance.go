package scheduleuc

import (
	"context"
	"strings"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/balance"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

const (
	balanceRows = 100
	noteMax     = 200
)

// ClientBalance is the sessions a client has left, and how they got there. A
// client passes no id. A trainer names one assigned client. A manager and the
// center account get not found.
func (s *Service) ClientBalance(ctx context.Context, userID, clientID string, headers membership.Headers) (port.Balance, error) {
	scope, clientID, err := s.person(ctx, userID, clientID, headers)
	if err != nil {
		return port.Balance{}, err
	}
	return s.Balance.FindBalance(ctx, scope.FitnessCenterID, clientID, balanceRows)
}

// AddBalance writes the first number, more sessions, or a correction.
func (s *Service) AddBalance(ctx context.Context, userID, clientID, reason string, delta int, note string, headers membership.Headers) (port.Balance, error) {
	scope, err := s.balanceTrainer(ctx, userID, clientID, headers)
	if err != nil {
		return port.Balance{}, err
	}
	note = strings.TrimSpace(note)
	if err := balance.Check(reason, delta, note); err != nil || len([]rune(note)) > noteMax {
		return port.Balance{}, &membership.AccessError{Code: membership.CodeValidation, Message: balance.ErrInvalid.Error()}
	}
	err = s.Balance.AddEntry(ctx, port.LedgerEntry{
		ID: newID(), FitnessCenterID: scope.FitnessCenterID, ClientUserID: clientID,
		TrainerUserID: scope.UserID, ActorUserID: scope.UserID, Delta: delta, Reason: reason, Note: note,
	})
	if err != nil {
		return port.Balance{}, err
	}
	return s.Balance.FindBalance(ctx, scope.FitnessCenterID, clientID, balanceRows)
}

// SetValidUntil sets the date shown beside the balance. An empty date clears
// it. The date is information only and takes no session away.
func (s *Service) SetValidUntil(ctx context.Context, userID, clientID, date string, headers membership.Headers) error {
	scope, err := s.balanceTrainer(ctx, userID, clientID, headers)
	if err != nil {
		return err
	}
	if date != "" {
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			return &membership.AccessError{Code: membership.CodeValidation, Message: "check the date"}
		}
	}
	return s.Balance.SetValidUntil(ctx, scope.FitnessCenterID, clientID, date)
}

// ReportEntry tells the trainer that the client sees a mistake in one row. The
// note stays with the row and is never part of an alert.
func (s *Service) ReportEntry(ctx context.Context, userID, entryID, note string, headers membership.Headers) error {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return err
	}
	entry, err := s.Balance.FindEntry(ctx, scope.FitnessCenterID, entryID)
	if err != nil {
		return err
	}
	if scope.Role != membership.RoleClient || entry.ClientUserID != scope.UserID {
		return user.ErrNotFound
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > noteMax {
		return &membership.AccessError{Code: membership.CodeValidation, Message: "check the note"}
	}
	trainerID, _, err := s.Schedule.AssignedTrainer(ctx, scope.FitnessCenterID, scope.UserID)
	if err != nil {
		return err
	}
	if err := s.Balance.NoteEntry(ctx, scope.FitnessCenterID, entryID, note); err != nil {
		return err
	}
	return s.Schedule.AddNotification(ctx, port.Notification{
		ID: newID(), FitnessCenterID: scope.FitnessCenterID, UserID: trainerID,
		Kind: "balance_report", BookingID: entry.BookingID, ClientUserID: scope.UserID,
	})
}

func (s *Service) balanceTrainer(ctx context.Context, userID, clientID string, headers membership.Headers) (membership.Scope, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return membership.Scope{}, err
	}
	if scope.Role != membership.RoleTrainer {
		return membership.Scope{}, user.ErrNotFound
	}
	return scope, s.assigned(ctx, scope, clientID)
}
