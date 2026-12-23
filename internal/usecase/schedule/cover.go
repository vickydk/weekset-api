package scheduleuc

import (
	"context"
	"errors"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Service) coverOpen(booking port.Booking) bool {
	return schedule.CoverOpen(schedule.Status(booking.Status), booking.EndsAt, s.now())
}

func (s *Service) coverReads(booking port.Booking) bool {
	return schedule.CoverReads(booking.Consent, schedule.Status(booking.Status), booking.EndsAt, s.now())
}

// FreeTrainers is who can take one session: active, at the same branch, with no
// session, no waiting move, and no closed hour at that time. The client's own
// trainer is in the list when another one covers now.
func (s *Service) FreeTrainers(ctx context.Context, userID, bookingID string, headers membership.Headers) ([]port.Person, error) {
	_, booking, err := s.managed(ctx, userID, bookingID, headers)
	if err != nil {
		return nil, err
	}
	people, err := s.Centers.ListPeople(ctx, booking.FitnessCenterID, booking.BranchID, false)
	if err != nil {
		return nil, err
	}
	out := []port.Person{}
	for _, person := range people {
		if person.Role != string(membership.RoleTrainer) || person.Status != string(membership.StatusActive) || person.UserID == booking.TrainerUserID {
			continue
		}
		free, err := s.freeFor(ctx, booking, person.UserID)
		if err != nil {
			return nil, err
		}
		if free {
			out = append(out, person)
		}
	}
	return out, nil
}

// Substitute gives one future session to another trainer. The client's own
// trainer stays the same, and choosing them again ends the cover.
func (s *Service) Substitute(ctx context.Context, userID, bookingID, trainerID string, headers membership.Headers) (port.Booking, error) {
	scope, booking, err := s.managed(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	if trainerID == booking.TrainerUserID {
		return port.Booking{}, invalid("choose another trainer")
	}
	own := booking.TrainerUserID
	if booking.CoverFor != "" {
		own = booking.CoverFor
	}
	coverFor := own
	if trainerID == own {
		coverFor = ""
	}
	err = s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		if err := s.Schedule.HoldTrainer(ctx, trainerID); err != nil {
			return err
		}
		trainer, err := s.Centers.FindMember(ctx, booking.FitnessCenterID, trainerID)
		if errors.Is(err, user.ErrNotFound) || err == nil && (trainer.Role != string(membership.RoleTrainer) ||
			trainer.Status != string(membership.StatusActive) || trainer.BranchID != booking.BranchID) {
			return invalid("trainer is not at this branch")
		}
		if err != nil {
			return err
		}
		free, err := s.freeFor(ctx, booking, trainerID)
		if err != nil {
			return err
		}
		if !free {
			return schedule.ErrHourBooked
		}
		if err := s.Schedule.GiveTo(ctx, booking.FitnessCenterID, booking.ID, trainerID, coverFor); err != nil {
			return refuse(err, schedule.ErrNotConfirmed)
		}
		return s.tellSubstitute(ctx, scope, booking, trainerID, own)
	})
	if err != nil {
		return port.Booking{}, err
	}
	return s.Schedule.FindBooking(ctx, booking.FitnessCenterID, booking.ID)
}

// tellSubstitute tells the client, and every trainer whose day changed.
func (s *Service) tellSubstitute(ctx context.Context, scope membership.Scope, booking port.Booking, trainerID, own string) error {
	kinds := map[string]string{booking.ClientUserID: "trainer_changed", booking.TrainerUserID: "cover_ended", trainerID: "cover_assigned"}
	if booking.TrainerUserID == own {
		kinds[own] = "cover_arranged"
	}
	if trainerID == own {
		kinds[own] = "cover_returned"
	}
	for _, person := range []string{booking.ClientUserID, booking.TrainerUserID, trainerID} {
		if err := s.tell(ctx, booking.FitnessCenterID, person, booking.ID, kinds[person]); err != nil {
			return err
		}
	}
	return s.Schedule.AddAudit(ctx, booking.FitnessCenterID, port.AuditEvent{
		ActorID: scope.UserID, Action: "booking.substitute", EntityType: "booking", EntityID: booking.ID,
	})
}

func (s *Service) freeFor(ctx context.Context, booking port.Booking, trainerID string) (bool, error) {
	held, err := s.Schedule.ListHeld(ctx, booking.FitnessCenterID, trainerID, booking.StartsAt, booking.EndsAt)
	if err != nil {
		return false, err
	}
	closed, err := s.Schedule.ListExceptions(ctx, booking.FitnessCenterID, trainerID, booking.StartsAt, booking.EndsAt)
	return len(held) == 0 && len(closed) == 0, err
}

// managed is one future confirmed session a manager or the center account may
// change. Anyone else gets not found.
func (s *Service) managed(ctx context.Context, userID, bookingID string, headers membership.Headers) (membership.Scope, port.Booking, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return membership.Scope{}, port.Booking{}, err
	}
	booking, err := s.Schedule.FindBooking(ctx, scope.FitnessCenterID, bookingID)
	if err != nil {
		return membership.Scope{}, port.Booking{}, err
	}
	runs := scope.Role == membership.RoleCenterAdmin || scope.Role == membership.RoleManager && booking.BranchID == scope.BranchID
	switch {
	case !runs:
		return membership.Scope{}, port.Booking{}, user.ErrNotFound
	case booking.Status != string(schedule.StatusConfirmed):
		return membership.Scope{}, port.Booking{}, schedule.ErrNotConfirmed
	case !booking.StartsAt.After(s.now()):
		return membership.Scope{}, port.Booking{}, schedule.ErrStarted
	}
	return scope, booking, nil
}

// AnswerCover is the client's yes or no to a cover trainer who reads the goal,
// the limits and the last session. The session goes ahead either way.
func (s *Service) AnswerCover(ctx context.Context, userID, bookingID string, share bool, headers membership.Headers) (port.Booking, error) {
	scope, booking, err := s.owned(ctx, userID, bookingID, headers)
	if err != nil {
		return port.Booking{}, err
	}
	err = s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		if err := s.Schedule.SetConsent(ctx, scope.FitnessCenterID, bookingID, share); err != nil {
			return refuse(err, schedule.ErrNotCovered)
		}
		return s.tellOther(ctx, scope, booking, "cover_answered")
	})
	if err != nil {
		return port.Booking{}, err
	}
	return s.Schedule.FindBooking(ctx, scope.FitnessCenterID, bookingID)
}

// SessionProfile is the goal and limits for the trainer of one session. shared
// is false when that trainer may not read them, and the profile is empty.
func (s *Service) SessionProfile(ctx context.Context, userID, bookingID string, headers membership.Headers) (profile port.TrainingProfile, shared bool, err error) {
	scope, booking, err := s.trained(ctx, userID, bookingID, headers)
	if err != nil {
		return port.TrainingProfile{}, false, err
	}
	if booking.CoverFor != "" {
		shared = s.coverReads(booking)
	} else {
		err = s.assigned(ctx, scope, booking.ClientUserID)
		if err != nil && !errors.Is(err, user.ErrNotFound) {
			return port.TrainingProfile{}, false, err
		}
		shared = err == nil
	}
	if !shared {
		return port.TrainingProfile{}, false, nil
	}
	profile, err = s.Training.FindProfile(ctx, scope.FitnessCenterID, booking.ClientUserID)
	if errors.Is(err, user.ErrNotFound) {
		return port.TrainingProfile{}, true, nil
	}
	return profile, true, err
}
