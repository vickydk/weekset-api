package memory

import (
	"context"
	"slices"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/training"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Store) LoggedSets(_ context.Context, centerID, clientID string) ([]training.Set, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []training.Set{}
	for _, log := range s.logs {
		at := s.bookingAt(centerID, log.BookingID)
		if at < 0 || s.bookings[at].ClientUserID != clientID || s.bookings[at].Status != string(schedule.StatusCompleted) {
			continue
		}
		for _, set := range log.Sets {
			load, err := training.ParseLoad(set.Load)
			if err != nil {
				continue
			}
			out = append(out, training.Set{
				SessionID: log.BookingID, StartsAt: s.bookings[at].StartsAt,
				Key: training.Key(set.ExerciseName), Name: set.ExerciseName, Reps: set.Reps, Load: load,
			})
		}
	}
	for _, plan := range s.solos {
		log, ok := s.soloLogs[plan.ID]
		if !ok || plan.FitnessCenterID != centerID || plan.ClientUserID != clientID {
			continue
		}
		noon, _ := time.ParseInLocation("2006-01-02 15:04", plan.PlanDate+" 12:00", schedule.Zone(s.zones[centerID]))
		for _, set := range log.Sets {
			load, err := training.ParseLoad(set.Load)
			if err != nil || !set.Done {
				continue
			}
			out = append(out, training.Set{
				SessionID: log.ID, Solo: true, StartsAt: noon, Key: training.Key(set.ExerciseName), Name: set.ExerciseName, Reps: set.Reps, Load: load,
			})
		}
	}
	slices.SortStableFunc(out, func(a, b training.Set) int { return a.StartsAt.Compare(b.StartsAt) })
	return out, nil
}

func (s *Store) FindProfile(_ context.Context, centerID, clientID string) (port.TrainingProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	profile, ok := s.profiles[memberKey(clientID, centerID)]
	if !ok {
		return port.TrainingProfile{}, user.ErrNotFound
	}
	return profile, nil
}

func (s *Store) SaveProfile(_ context.Context, profile port.TrainingProfile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profiles[memberKey(profile.ClientUserID, profile.FitnessCenterID)] = profile
	return nil
}

func (s *Store) DeleteProfile(_ context.Context, centerID, clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.profiles, memberKey(clientID, centerID))
	return nil
}
