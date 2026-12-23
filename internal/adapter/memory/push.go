package memory

import (
	"context"
	"slices"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/exercise"
	"github.com/vickydk/weekset-api/internal/domain/push"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Queued adds an alert, as a new notice does in Postgres.
func (s *Store) Queued(delivery port.PushDelivery) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue = append(s.queue, delivery)
}

// Queue is every alert that still waits.
func (s *Store) Queue() []port.PushDelivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.queue)
}

// Devices is every phone.
func (s *Store) Devices() []port.Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.devices)
}

func (s *Store) SaveDevice(_ context.Context, device port.Device) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, known := range s.devices {
		if known.Token != device.Token {
			continue
		}
		if known.UserID == device.UserID {
			device.ID = known.ID
		}
		s.devices[i] = device
		return device.ID, nil
	}
	s.devices = append(s.devices, device)
	return device.ID, nil
}

func (s *Store) RemoveDevice(_ context.Context, userID, deviceID string) error {
	return s.dropDevice(func(device port.Device) bool { return device.ID == deviceID && device.UserID == userID })
}

func (s *Store) DropToken(_ context.Context, token string) error {
	_ = s.dropDevice(func(device port.Device) bool { return device.Token == token })
	return nil
}

func (s *Store) dropDevice(match func(port.Device) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := len(s.devices)
	s.devices = slices.DeleteFunc(s.devices, match)
	if len(s.devices) == before {
		return user.ErrNotFound
	}
	return nil
}

func (s *Store) FindPushSettings(_ context.Context, userID string) (push.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if settings, ok := s.pushSettings[userID]; ok {
		return settings, nil
	}
	return push.DefaultSettings, nil
}

func (s *Store) SavePushSettings(_ context.Context, userID string, settings push.Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pushSettings == nil {
		s.pushSettings = map[string]push.Settings{}
	}
	s.pushSettings[userID] = settings
	return nil
}

func (s *Store) TakeDeliveries(_ context.Context, limit int, _ time.Duration) ([]port.PushDelivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.PushDelivery{}
	for i := range s.queue {
		if len(out) < limit {
			s.queue[i].Attempts++
			out = append(out, s.queue[i])
		}
	}
	return out, nil
}

func (s *Store) RetryDelivery(context.Context, int64, time.Duration) error { return nil }

func (s *Store) FinishDelivery(_ context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queue = slices.DeleteFunc(s.queue, func(row port.PushDelivery) bool { return row.ID == id })
	return nil
}

// RequestDeletion keeps the first request of an account.
func (s *Store) RequestDeletion(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.deletions, userID) {
		s.deletions = append(s.deletions, userID)
	}
	return nil
}

// Deletions is every account that asked to be deleted.
func (s *Store) Deletions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.deletions)
}

func (s *Store) ListExercises(context.Context) ([]port.Exercise, error) {
	out := make([]port.Exercise, 0, len(exercise.Catalog))
	for _, movement := range exercise.Catalog {
		out = append(out, port.Exercise{Slug: movement.Slug, Name: movement.Name})
	}
	return out, nil
}
