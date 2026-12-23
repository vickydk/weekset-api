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

// SetPolicy saves the trainer's rule for sessions booked from now on.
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
	outcome, err := s.cancelOutcome(scope, booking)
	if err != nil {
		return CancelPreview{}, err
	}
	return CancelPreview{Late: outcome.Status == schedule.StatusLateCancelled, Counts: outcome.Counts, Policy: booking.Rule}, nil
}

// NoShow records that the client did not come.
func (s *Service) NoShow(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error) {
	scope, booking, err := s.trained(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	outcome, err := booking.Rule.NoShow(schedule.Status(booking.Status), booking.StartsAt, s.now())
	if err != nil {
		return port.Booking{}, err
	}
	if booking.CoverFor != "" && booking.Consent == nil && booking.ComingAt.IsZero() {
		// Nobody knows whether the client saw that another trainer takes it.
		outcome.Counts = false
	}
	return s.end(ctx, scope, booking, outcome, schedule.ErrNotConfirmed)
}

// Waive makes a missed session stop counting.
func (s *Service) Waive(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error) {
	scope, booking, err := s.trained(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	err = s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		if err := s.Schedule.Waive(ctx, scope.FitnessCenterID, bookingID, scope.UserID); err != nil {
			return refuse(err, schedule.ErrCannotWaive)
		}
		return s.tellOther(ctx, scope, booking, "waived")
	})
	counts := false
	booking.Counts = &counts
	return booking, err
}

// cancelOutcome is what a cancel becomes now. A client who does not want the
// cover trainer, or whose request to move was in time and still waits, cancels
// until the start without using a session.
func (s *Service) cancelOutcome(scope membership.Scope, booking port.Booking) (schedule.Outcome, error) {
	outcome, err := booking.Rule.Cancel(schedule.Status(booking.Status), scope.Role == membership.RoleTrainer, booking.StartsAt, s.now())
	if err == nil && (booking.CoverFor != "" || booking.AskedInTime()) {
		return schedule.Outcome{Status: schedule.StatusCancelled}, nil
	}
	return outcome, err
}

func (s *Service) cancel(ctx context.Context, scope membership.Scope, booking port.Booking) (port.Booking, error) {
	outcome, err := s.cancelOutcome(scope, booking)
	if err != nil {
		return port.Booking{}, err
	}
	return s.end(ctx, scope, booking, outcome, schedule.ErrCannotCancel)
}

// end stores the outcome when the session is still as it was read.
func (s *Service) end(ctx context.Context, scope membership.Scope, booking port.Booking, outcome schedule.Outcome, refused error) (port.Booking, error) {
	err := s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		err := s.Schedule.SaveOutcome(ctx, scope.FitnessCenterID, booking.ID, scope.UserID, schedule.Status(booking.Status), outcome)
		if err != nil {
			return refuse(err, refused)
		}
		return s.tellOther(ctx, scope, booking, string(outcome.Status))
	})
	if err != nil {
		return port.Booking{}, err
	}
	booking.Status = string(outcome.Status)
	booking.Counts = &outcome.Counts
	booking.Move = nil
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
