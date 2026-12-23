package scheduleuc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/training"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

const (
	goalMax      = 200
	limitsMax    = 500
	exerciseMax  = 100
	repsMax      = 999
	recentMax    = 5
	nextWithin   = 90 * 24 * time.Hour
	draftFrom    = "last_session"
	draftSaved   = "existing"
	draftNothing = "empty"
)

// person is whose training the caller may read. A client passes no id. A
// trainer names one assigned client. A manager and the center account get not found.
func (s *Service) person(ctx context.Context, userID, clientID string, headers membership.Headers) (membership.Scope, string, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return membership.Scope{}, "", err
	}
	switch {
	case scope.Role == membership.RoleClient && clientID == "":
		return scope, scope.UserID, nil
	case scope.Role == membership.RoleTrainer:
		return scope, clientID, s.assigned(ctx, scope, clientID)
	default:
		return membership.Scope{}, "", user.ErrNotFound
	}
}

// cleanSets checks every set and stores each load with a dot. The message
// names the exercise and the set.
func cleanSets(sets []port.SessionSet) ([]port.SessionSet, error) {
	out := make([]port.SessionSet, 0, len(sets))
	number := map[string]int{}
	for _, set := range sets {
		set.ExerciseName = strings.TrimSpace(set.ExerciseName)
		if set.ExerciseName == "" || len([]rune(set.ExerciseName)) > exerciseMax {
			return nil, invalid("check the exercise names")
		}
		number[set.ExerciseName]++
		where := fmt.Sprintf("%s, set %d", set.ExerciseName, number[set.ExerciseName])
		if set.Reps < 1 || set.Reps > repsMax {
			return nil, invalid("check the reps of " + where)
		}
		load, err := training.ParseLoad(set.Load)
		if err != nil || set.Unit != "kg" {
			return nil, invalid("check the load of " + where)
		}
		set.Load = load.String()
		out = append(out, set)
	}
	return out, nil
}

func invalid(message string) error {
	return &membership.AccessError{Code: membership.CodeValidation, Message: message}
}

// LogDraft is what the trainer's form opens with. Log.UpdatedAt is zero unless
// the log is already saved. Exercises holds the client's earlier loads.
type LogDraft struct {
	Source    string
	Log       port.SessionLog
	Exercises []training.Exercise
	// AskLimits is true for a cover trainer who may not read them. The trainer
	// asks the client before the session.
	AskLimits bool
}

// Draft returns the saved log, or the sets of the client's session before this
// one. It never copies the old note.
func (s *Service) Draft(ctx context.Context, userID, bookingID string, headers membership.Headers) (LogDraft, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return LogDraft{}, err
	}
	booking, err := s.Schedule.FindBooking(ctx, scope.FitnessCenterID, bookingID)
	if err != nil || scope.Role != membership.RoleTrainer || booking.TrainerUserID != scope.UserID {
		return LogDraft{}, user.ErrNotFound
	}
	saved, err := s.Schedule.FindLog(ctx, scope.FitnessCenterID, bookingID)
	hasLog := err == nil
	if err != nil && !errors.Is(err, user.ErrNotFound) {
		return LogDraft{}, err
	}
	if err := schedule.CanWriteLog(schedule.Status(booking.Status), hasLog); err != nil {
		return LogDraft{}, err
	}
	if hasLog && booking.CoverFor != "" && !s.coverOpen(booking) {
		return LogDraft{}, user.ErrNotFound
	}
	if booking.CoverFor != "" && !s.coverReads(booking) {
		draft := LogDraft{Source: draftNothing, Log: port.SessionLog{BookingID: bookingID}, AskLimits: true}
		if hasLog {
			draft.Source, draft.Log = draftSaved, saved
		}
		return draft, nil
	}
	all, err := s.Training.LoggedSets(ctx, scope.FitnessCenterID, booking.ClientUserID)
	if err != nil {
		return LogDraft{}, err
	}
	earlier := []training.Set{}
	for _, set := range all {
		if set.StartsAt.Before(booking.StartsAt) {
			earlier = append(earlier, set)
		}
	}
	draft := LogDraft{Source: draftNothing, Log: port.SessionLog{BookingID: bookingID}, Exercises: training.Progress(earlier)}
	if hasLog {
		draft.Source, draft.Log = draftSaved, saved
		return draft, nil
	}
	last := ""
	for _, set := range earlier {
		if !set.Solo {
			last = set.SessionID
		}
	}
	if last == "" {
		return draft, nil
	}
	draft.Source = draftFrom
	for _, set := range earlier {
		if set.SessionID == last {
			draft.Log.Sets = append(draft.Log.Sets, port.SessionSet{ExerciseName: set.Name, Reps: set.Reps, Load: set.Load.String(), Unit: "kg"})
		}
	}
	return draft, nil
}

// ClientCard is one client with the next session. Next is nil when none is planned.
type ClientCard struct {
	Client port.AssignedClient
	Next   *port.Booking
	Recent []port.Booking
}

// ClientCards lists the trainer's clients.
func (s *Service) ClientCards(ctx context.Context, userID string, headers membership.Headers) ([]ClientCard, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return nil, err
	}
	if scope.Role != membership.RoleTrainer {
		return nil, user.ErrNotFound
	}
	clients, err := s.Schedule.AssignedClients(ctx, scope.FitnessCenterID, scope.UserID)
	if err != nil {
		return nil, err
	}
	rows, err := s.Schedule.ListBookings(ctx, scope.FitnessCenterID, "", scope.UserID, s.now(), s.now().Add(nextWithin))
	if err != nil {
		return nil, err
	}
	next := map[string]*port.Booking{}
	for _, row := range rows {
		held := next[row.ClientUserID]
		if schedule.HoldsSlot(schedule.Status(row.Status)) && (held == nil || row.StartsAt.Before(held.StartsAt)) {
			next[row.ClientUserID] = &row
		}
	}
	out := make([]ClientCard, 0, len(clients))
	for _, client := range clients {
		out = append(out, ClientCard{Client: client, Next: next[client.UserID]})
	}
	return out, nil
}

// ClientPage is one client's page.
func (s *Service) ClientPage(ctx context.Context, userID, clientID string, headers membership.Headers) (ClientCard, error) {
	cards, err := s.ClientCards(ctx, userID, headers)
	if err != nil {
		return ClientCard{}, err
	}
	for _, card := range cards {
		if card.Client.UserID != clientID {
			continue
		}
		page, err := s.History(ctx, userID, clientID, s.now(), recentMax, headers)
		card.Recent = page.Bookings
		return card, err
	}
	return ClientCard{}, user.ErrNotFound
}

// Progress is each exercise the client has done, and the center's zone for dates.
func (s *Service) Progress(ctx context.Context, userID, clientID string, headers membership.Headers) ([]training.Exercise, *time.Location, error) {
	scope, clientID, err := s.person(ctx, userID, clientID, headers)
	if err != nil {
		return nil, nil, err
	}
	zone, err := s.Schedule.CenterZone(ctx, scope.FitnessCenterID)
	if err != nil {
		return nil, nil, err
	}
	sets, err := s.Training.LoggedSets(ctx, scope.FitnessCenterID, clientID)
	if err != nil {
		return nil, nil, err
	}
	return training.Progress(sets), schedule.Zone(zone), nil
}

// Profile is the goal and limits. A client without one gets an empty profile.
func (s *Service) Profile(ctx context.Context, userID, clientID string, headers membership.Headers) (port.TrainingProfile, error) {
	scope, clientID, err := s.person(ctx, userID, clientID, headers)
	if err != nil {
		return port.TrainingProfile{}, err
	}
	profile, err := s.Training.FindProfile(ctx, scope.FitnessCenterID, clientID)
	if errors.Is(err, user.ErrNotFound) {
		return port.TrainingProfile{}, nil
	}
	return profile, err
}

// SetProfile replaces the goal and limits, and marks them checked today at the center.
func (s *Service) SetProfile(ctx context.Context, userID, clientID, goal, limits string, headers membership.Headers) (port.TrainingProfile, error) {
	scope, clientID, err := s.person(ctx, userID, clientID, headers)
	if err != nil {
		return port.TrainingProfile{}, err
	}
	goal, limits = strings.TrimSpace(goal), strings.TrimSpace(limits)
	if len([]rune(goal)) > goalMax || len([]rune(limits)) > limitsMax {
		return port.TrainingProfile{}, invalid("the goal or the limits are too long")
	}
	zone, err := s.Schedule.CenterZone(ctx, scope.FitnessCenterID)
	if err != nil {
		return port.TrainingProfile{}, err
	}
	profile := port.TrainingProfile{
		FitnessCenterID: scope.FitnessCenterID, ClientUserID: clientID, Goal: goal, Limits: limits,
		CheckedOn: schedule.LocalDay(s.now(), schedule.Zone(zone)), UpdatedBy: scope.UserID, UpdatedAt: s.now(),
	}
	return profile, s.Training.SaveProfile(ctx, profile)
}

// DeleteProfile is for the client only.
func (s *Service) DeleteProfile(ctx context.Context, userID string, headers membership.Headers) error {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return err
	}
	if scope.Role != membership.RoleClient {
		return user.ErrNotFound
	}
	return s.Training.DeleteProfile(ctx, scope.FitnessCenterID, scope.UserID)
}
