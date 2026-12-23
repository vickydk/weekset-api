package scheduleuc

import (
	"context"
	"errors"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// CancelPreview is what a cancel would do now.
type CancelPreview struct {
	Late   bool
	Counts bool
	Policy schedule.Policy
}

// Policy is the trainer's own rule, or the rule of the client's trainer.
func (s *Service) Policy(ctx context.Context, userID string, headers membership.Headers) (schedule.Policy, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return schedule.Policy{}, err
	}
	switch scope.Role {
	case membership.RoleTrainer:
		return s.policyOf(ctx, scope.FitnessCenterID, scope.UserID)
	case membership.RoleClient:
		trainerID, _, err := s.Schedule.AssignedTrainer(ctx, scope.FitnessCenterID, scope.UserID)
		if err != nil {
			return schedule.Policy{}, err
		}
		return s.policyOf(ctx, scope.FitnessCenterID, trainerID)
	default:
		return schedule.Policy{}, user.ErrNotFound
	}
}

// SetPolicy saves the trainer's rule for sessions that end from now on.
func (s *Service) SetPolicy(ctx context.Context, userID string, policy schedule.Policy, headers membership.Headers) error {
	scope, err := s.trainer(ctx, userID, headers)
	if err != nil {
		return err
	}
	if policy.CutoffHours < 0 || policy.CutoffHours > schedule.MaxCutoffHours {
		return &membership.AccessError{Code: membership.CodeValidation, Message: "check the cut-off"}
	}
	return s.Schedule.SavePolicy(ctx, scope.FitnessCenterID, scope.UserID, policy)
}

// PreviewCancel tells the caller whether a cancel would count, before they do it.
func (s *Service) PreviewCancel(ctx context.Context, userID, bookingID string, headers membership.Headers) (CancelPreview, error) {
	scope, booking, err := s.party(ctx, userID, bookingID, headers)
	if err != nil {
		return CancelPreview{}, err
	}
	policy, err := s.policyOf(ctx, scope.FitnessCenterID, booking.TrainerUserID)
	if err != nil {
		return CancelPreview{}, err
	}
	outcome, err := policy.Cancel(schedule.Status(booking.Status), scope.Role == membership.RoleTrainer, booking.StartsAt, s.now())
	if err != nil {
		return CancelPreview{}, err
	}
	return CancelPreview{Late: outcome.Status == schedule.StatusLateCancelled, Counts: outcome.Counts, Policy: policy}, nil
}

// NoShow records that the client did not come.
func (s *Service) NoShow(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error) {
	scope, booking, err := s.trained(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	policy, err := s.policyOf(ctx, scope.FitnessCenterID, scope.UserID)
	if err != nil {
		return port.Booking{}, err
	}
	outcome, err := policy.NoShow(schedule.Status(booking.Status), booking.StartsAt, s.now())
	if err != nil {
		return port.Booking{}, err
	}
	return s.end(ctx, scope, booking, outcome, schedule.ErrNotConfirmed)
}

// Waive makes a missed session stop counting.
func (s *Service) Waive(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error) {
	scope, booking, err := s.trained(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	if err := s.Schedule.Waive(ctx, scope.FitnessCenterID, bookingID, scope.UserID); err != nil {
		return port.Booking{}, refuse(err, schedule.ErrCannotWaive)
	}
	counts := false
	booking.Counts = &counts
	s.tellOther(ctx, scope, booking, "waived")
	return booking, nil
}

func (s *Service) cancel(ctx context.Context, scope membership.Scope, booking port.Booking) (port.Booking, error) {
	policy, err := s.policyOf(ctx, scope.FitnessCenterID, booking.TrainerUserID)
	if err != nil {
		return port.Booking{}, err
	}
	outcome, err := policy.Cancel(schedule.Status(booking.Status), scope.Role == membership.RoleTrainer, booking.StartsAt, s.now())
	if err != nil {
		return port.Booking{}, err
	}
	return s.end(ctx, scope, booking, outcome, schedule.ErrCannotCancel)
}

// end stores the outcome when the session is still as it was read.
func (s *Service) end(ctx context.Context, scope membership.Scope, booking port.Booking, outcome schedule.Outcome, refused error) (port.Booking, error) {
	err := s.Schedule.SaveOutcome(ctx, scope.FitnessCenterID, booking.ID, scope.UserID, schedule.Status(booking.Status), outcome)
	if err != nil {
		return port.Booking{}, refuse(err, refused)
	}
	booking.Status = string(outcome.Status)
	booking.Counts = &outcome.Counts
	s.tellOther(ctx, scope, booking, booking.Status)
	return booking, nil
}

// party is the trainer or the client of one booking. Anyone else gets not found.
func (s *Service) party(ctx context.Context, userID, bookingID string, headers membership.Headers) (membership.Scope, port.Booking, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return membership.Scope{}, port.Booking{}, err
	}
	booking, err := s.Schedule.FindBooking(ctx, scope.FitnessCenterID, bookingID)
	if err != nil {
		return membership.Scope{}, port.Booking{}, err
	}
	trains := scope.Role == membership.RoleTrainer && booking.TrainerUserID == scope.UserID
	owns := scope.Role == membership.RoleClient && booking.ClientUserID == scope.UserID
	if !trains && !owns {
		return membership.Scope{}, port.Booking{}, user.ErrNotFound
	}
	return scope, booking, nil
}

func (s *Service) trained(ctx context.Context, userID, bookingID string, headers membership.Headers) (membership.Scope, port.Booking, error) {
	scope, booking, err := s.party(ctx, userID, bookingID, headers)
	if err == nil && scope.Role != membership.RoleTrainer {
		err = user.ErrNotFound
	}
	return scope, booking, err
}

func (s *Service) policyOf(ctx context.Context, centerID, trainerID string) (schedule.Policy, error) {
	policy, err := s.Schedule.FindPolicy(ctx, centerID, trainerID)
	if errors.Is(err, user.ErrNotFound) {
		return schedule.DefaultPolicy, nil
	}
	return policy, err
}
