package scheduleuc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/exercise"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/training"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

const (
	soloNoteMax = 500
	soloItemMax = 50
	soloSetMax  = 500
)

// AssignSolo replaces the whole plan of one date, today or later at the center.
// It does not create a booking. When the client already has a result, the
// trainer confirms with replaceLogged.
func (s *Service) AssignSolo(ctx context.Context, userID, clientID, planDate string, items []port.SoloItem, replaceLogged bool, headers membership.Headers) (port.SoloPlan, error) {
	scope, err := s.balanceTrainer(ctx, userID, clientID, headers)
	if err != nil {
		return port.SoloPlan{}, err
	}
	if len(items) == 0 || len(items) > soloItemMax {
		return port.SoloPlan{}, invalid("check the plan")
	}
	for i, item := range items {
		item.CustomName = strings.TrimSpace(item.CustomName)
		known := knownMovement(item.Slug) && item.CustomName == ""
		typed := item.Slug == "" && item.CustomName != "" && len([]rune(item.CustomName)) <= exerciseMax
		if !known && !typed || item.Sets < 1 || item.Sets > repsMax || item.Reps < 1 || item.Reps > repsMax ||
			item.RestSeconds < 0 || item.RestSeconds > 3600 {
			return port.SoloPlan{}, invalid(fmt.Sprintf("check exercise %d of the plan", i+1))
		}
		items[i] = item
	}
	today, _, err := s.today(ctx, scope.FitnessCenterID)
	if err != nil {
		return port.SoloPlan{}, err
	}
	if _, err := time.Parse(time.DateOnly, planDate); err != nil || planDate < today {
		return port.SoloPlan{}, invalid("choose today or a later date")
	}
	id, err := s.Schedule.SaveSolo(ctx, port.SoloPlan{
		ID: newID(), FitnessCenterID: scope.FitnessCenterID, BranchID: scope.BranchID,
		ClientUserID: clientID, TrainerUserID: scope.UserID, PlanDate: planDate, Items: items,
	}, replaceLogged)
	if err != nil {
		return port.SoloPlan{}, err
	}
	return s.Schedule.FindSoloByID(ctx, scope.FitnessCenterID, id)
}

// Clients lists the people assigned to this trainer.
func (s *Service) Clients(ctx context.Context, userID string, headers membership.Headers) ([]port.AssignedClient, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return nil, err
	}
	if scope.Role != membership.RoleTrainer {
		return nil, user.ErrNotFound
	}
	return s.Schedule.AssignedClients(ctx, scope.FitnessCenterID, scope.UserID)
}

// Solo returns the plan for that date. A missing plan is not found, not an empty booking.
func (s *Service) Solo(ctx context.Context, userID, clientID, planDate string, headers membership.Headers) (port.SoloPlan, error) {
	if clientID == userID {
		clientID = ""
	}
	scope, clientID, err := s.person(ctx, userID, clientID, headers)
	if err != nil {
		return port.SoloPlan{}, err
	}
	if _, err := time.Parse(time.DateOnly, planDate); err != nil {
		return port.SoloPlan{}, invalid("check the date")
	}
	return s.Schedule.FindSolo(ctx, scope.FitnessCenterID, clientID, planDate)
}

// UpcomingSolo is the client's plans from today for the next two weeks.
func (s *Service) UpcomingSolo(ctx context.Context, userID string, headers membership.Headers) ([]port.SoloPlan, error) {
	scope, clientID, err := s.person(ctx, userID, "", headers)
	if err != nil {
		return nil, err
	}
	today, loc, err := s.today(ctx, scope.FitnessCenterID)
	if err != nil {
		return nil, err
	}
	last := schedule.LocalDay(s.now().In(loc).AddDate(0, 0, schedule.SoloAhead), loc)
	return s.Schedule.ListSolos(ctx, scope.FitnessCenterID, clientID, today, last)
}

// DeleteSolo removes a plan that has no result.
func (s *Service) DeleteSolo(ctx context.Context, userID, clientID, planDate string, headers membership.Headers) error {
	scope, err := s.balanceTrainer(ctx, userID, clientID, headers)
	if err != nil {
		return err
	}
	plan, err := s.Solo(ctx, userID, clientID, planDate, headers)
	if err != nil {
		return err
	}
	return s.Schedule.DeleteSolo(ctx, scope.FitnessCenterID, plan.ID)
}

// LogSolo stores what the client did. It uses no session from the balance.
func (s *Service) LogSolo(ctx context.Context, userID, planID, note string, sets []port.SoloSet, finished bool, headers membership.Headers) (port.SoloLog, error) {
	scope, plan, err := s.soloPlan(ctx, userID, planID, headers)
	if err != nil {
		return port.SoloLog{}, err
	}
	if scope.Role != membership.RoleClient {
		return port.SoloLog{}, user.ErrNotFound
	}
	_, loc, err := s.today(ctx, scope.FitnessCenterID)
	if err != nil {
		return port.SoloLog{}, err
	}
	if !schedule.SoloOpen(plan.PlanDate, s.now(), loc) {
		return port.SoloLog{}, schedule.ErrSoloClosed
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > soloNoteMax || len(sets) == 0 || len(sets) > soloSetMax {
		return port.SoloLog{}, invalid("check the note and the sets")
	}
	clean := make([]port.SoloSet, 0, len(sets))
	for _, set := range sets {
		set.ExerciseName = strings.TrimSpace(set.ExerciseName)
		if set.ExerciseName == "" || len([]rune(set.ExerciseName)) > exerciseMax || set.Reps < 1 || set.Reps > repsMax {
			return port.SoloLog{}, invalid("check the note and the sets")
		}
		if set.Load = strings.TrimSpace(set.Load); set.Load != "" {
			load, err := training.ParseLoad(set.Load)
			if err != nil {
				return port.SoloLog{}, invalid("check the load of " + set.ExerciseName)
			}
			set.Load = load.String()
		}
		clean = append(clean, set)
	}
	trainerID, _, err := s.Schedule.AssignedTrainer(ctx, scope.FitnessCenterID, scope.UserID)
	if err != nil {
		trainerID = plan.TrainerUserID
	}
	err = s.Schedule.SaveSoloLog(ctx, port.SoloLog{
		ID: newID(), PlanID: planID, FitnessCenterID: scope.FitnessCenterID, Note: note, Finished: finished, UpdatedAt: s.now(), Sets: clean,
	}, port.Notification{
		ID: newID(), FitnessCenterID: scope.FitnessCenterID, UserID: trainerID, Kind: "solo_done", ClientUserID: scope.UserID,
	})
	if err != nil {
		return port.SoloLog{}, err
	}
	return s.Schedule.FindSoloLog(ctx, scope.FitnessCenterID, planID)
}

// SoloResult is for the client and the assigned trainer.
func (s *Service) SoloResult(ctx context.Context, userID, planID string, headers membership.Headers) (port.SoloLog, error) {
	scope, _, err := s.soloPlan(ctx, userID, planID, headers)
	if err != nil {
		return port.SoloLog{}, err
	}
	return s.Schedule.FindSoloLog(ctx, scope.FitnessCenterID, planID)
}

// soloPlan is one plan the caller may read. Anyone else gets not found.
func (s *Service) soloPlan(ctx context.Context, userID, planID string, headers membership.Headers) (membership.Scope, port.SoloPlan, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return membership.Scope{}, port.SoloPlan{}, err
	}
	plan, err := s.Schedule.FindSoloByID(ctx, scope.FitnessCenterID, planID)
	if err != nil {
		return membership.Scope{}, port.SoloPlan{}, err
	}
	switch {
	case scope.Role == membership.RoleClient && plan.ClientUserID == scope.UserID:
		return scope, plan, nil
	case scope.Role == membership.RoleTrainer:
		return scope, plan, s.assigned(ctx, scope, plan.ClientUserID)
	default:
		return membership.Scope{}, port.SoloPlan{}, user.ErrNotFound
	}
}

// today is the calendar day at the center.
func (s *Service) today(ctx context.Context, centerID string) (string, *time.Location, error) {
	zone, err := s.Schedule.CenterZone(ctx, centerID)
	if err != nil {
		return "", nil, err
	}
	loc := schedule.Zone(zone)
	return schedule.LocalDay(s.now(), loc), loc, nil
}

func knownMovement(slug string) bool {
	for _, movement := range exercise.Catalog {
		if movement.Slug == slug {
			return true
		}
	}
	return false
}
