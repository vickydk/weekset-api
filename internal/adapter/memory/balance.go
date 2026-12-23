package memory

import (
	"context"
	"slices"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/balance"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Store) SaveOutcome(_ context.Context, centerID, bookingID, actorID string, from schedule.Status, outcome schedule.Outcome) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.bookingAt(centerID, bookingID)
	if at < 0 {
		return user.ErrNotFound
	}
	if s.bookings[at].Status != string(from) {
		return schedule.ErrStatusChanged
	}
	s.setStatus(at, outcome.Status)
	s.finish(at, actorID, outcome)
	return nil
}

func (s *Store) Waive(_ context.Context, centerID, bookingID, actorID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.bookingAt(centerID, bookingID)
	if at < 0 {
		return user.ErrNotFound
	}
	booking := s.bookings[at]
	missed := booking.Status == string(schedule.StatusNoShow) || booking.Status == string(schedule.StatusLateCancelled)
	if !missed || booking.Counts == nil || !*booking.Counts {
		return schedule.ErrStatusChanged
	}
	counts := false
	s.bookings[at].Counts = &counts
	if slices.ContainsFunc(s.ledger, func(row port.LedgerEntry) bool { return row.BookingID == bookingID }) {
		s.append(booking, actorID, balance.ReasonWaived, 1)
	}
	return nil
}

func (s *Store) FindPolicy(_ context.Context, centerID, trainerID string) (schedule.Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	policy, ok := s.policies[memberKey(trainerID, centerID)]
	if !ok {
		return schedule.Policy{}, user.ErrNotFound
	}
	return policy, nil
}

func (s *Store) SavePolicy(_ context.Context, centerID, trainerID string, policy schedule.Policy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.policies[memberKey(trainerID, centerID)] = policy
	return nil
}

func (s *Store) FindBalance(_ context.Context, centerID, clientID string, limit int) (port.Balance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := port.Balance{ValidUntil: s.validUntil[memberKey(clientID, centerID)], Entries: []port.LedgerEntry{}}
	for _, row := range s.ledger {
		if row.FitnessCenterID != centerID || row.ClientUserID != clientID {
			continue
		}
		out.Started = true
		out.Left += row.Delta
		row.Left = out.Left
		out.Entries = append(out.Entries, s.actorNamed(row))
	}
	slices.Reverse(out.Entries)
	if len(out.Entries) > limit {
		out.Entries = out.Entries[:limit]
	}
	return out, nil
}

func (s *Store) AddEntry(_ context.Context, entry port.LedgerEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	started := s.started(entry.FitnessCenterID, entry.ClientUserID)
	if entry.Reason == balance.ReasonOpening && started {
		return balance.ErrStarted
	}
	if entry.Reason != balance.ReasonOpening && !started {
		return balance.ErrNotStarted
	}
	entry.CreatedAt = time.Now().UTC()
	s.record(entry)
	return nil
}

func (s *Store) NoteEntry(_ context.Context, centerID, entryID, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, row := range s.ledger {
		if row.FitnessCenterID == centerID && row.ID == entryID {
			s.ledger[i].ClientNote = note
		}
	}
	return nil
}

func (s *Store) FindEntry(_ context.Context, centerID, entryID string) (port.LedgerEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, row := range s.ledger {
		if row.FitnessCenterID == centerID && row.ID == entryID {
			return s.actorNamed(row), nil
		}
	}
	return port.LedgerEntry{}, user.ErrNotFound
}

func (s *Store) SetValidUntil(_ context.Context, centerID, clientID, date string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.validUntil[memberKey(clientID, centerID)] = date
	return nil
}

// finish stores whether the session counts and uses one. The caller holds the lock.
func (s *Store) finish(at int, actorID string, outcome schedule.Outcome) {
	counts := outcome.Counts
	s.bookings[at].Counts = &counts
	s.bookings[at].ByTrainer = outcome.Status == schedule.StatusCancelled && actorID != s.bookings[at].ClientUserID
	booking := s.bookings[at]
	if counts && s.started(booking.FitnessCenterID, booking.ClientUserID) {
		s.append(booking, actorID, string(outcome.Status), -1)
	}
}

func (s *Store) append(booking port.Booking, actorID, reason string, delta int) {
	s.record(port.LedgerEntry{
		ID: booking.ID + ":" + reason, FitnessCenterID: booking.FitnessCenterID, ClientUserID: booking.ClientUserID,
		TrainerUserID: booking.TrainerUserID, ActorUserID: actorID, BookingID: booking.ID, SessionAt: booking.StartsAt,
		Delta: delta, Reason: reason, CreatedAt: time.Now().UTC(),
	})
}

// record adds one row and gives one low notice for each top-up. The caller holds the lock.
func (s *Store) record(entry port.LedgerEntry) {
	before, topUp := 0, ""
	s.ledger = append(s.ledger, entry)
	for _, row := range s.ledger {
		if row.FitnessCenterID != entry.FitnessCenterID || row.ClientUserID != entry.ClientUserID {
			continue
		}
		before += row.Delta
		if row.Reason == balance.ReasonOpening || row.Reason == balance.ReasonAdded {
			topUp = row.ID
		}
	}
	before -= entry.Delta
	key := memberKey(entry.ClientUserID, entry.FitnessCenterID)
	if !balance.TurnsLow(before, before+entry.Delta) || s.lowNoticed[key] == topUp {
		return
	}
	s.lowNoticed[key] = topUp
	s.tellBoth(entry.FitnessCenterID, entry.ClientUserID, entry.TrainerUserID, balance.NoticeLow+":"+topUp, balance.NoticeLow)
}

func (s *Store) tellBoth(centerID, clientID, trainerID, id, kind string) {
	for _, person := range []string{clientID, trainerID} {
		s.notices = append(s.notices, port.Notification{
			ID: id + ":" + person, FitnessCenterID: centerID, UserID: person, Kind: kind, ClientUserID: clientID, CreatedAt: time.Now().UTC(),
		})
	}
}

func (s *Store) NoticeValidUntil(_ context.Context, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, assignment := range s.assignments {
		centerID, clientID := assignment.FitnessCenterID, assignment.ClientUserID
		key := memberKey(clientID, centerID)
		until := s.validUntil[key]
		if until == "" || s.untilNoticed[key] == until || !s.started(centerID, clientID) {
			continue
		}
		today := schedule.LocalDay(now, schedule.Zone(s.zones[centerID]))
		last := schedule.LocalDay(now.AddDate(0, 0, balance.UntilDays), schedule.Zone(s.zones[centerID]))
		if until < today || until > last {
			continue
		}
		s.untilNoticed[key] = until
		s.tellBoth(centerID, clientID, assignment.TrainerUserID, balance.NoticeUntil+":"+until, balance.NoticeUntil)
	}
	return nil
}

func (s *Store) started(centerID, clientID string) bool {
	return slices.ContainsFunc(s.ledger, func(row port.LedgerEntry) bool {
		return row.FitnessCenterID == centerID && row.ClientUserID == clientID
	})
}

func (s *Store) bookingAt(centerID, bookingID string) int {
	return slices.IndexFunc(s.bookings, func(booking port.Booking) bool {
		return booking.FitnessCenterID == centerID && booking.ID == bookingID
	})
}

func (s *Store) actorNamed(row port.LedgerEntry) port.LedgerEntry {
	if account, ok := s.users[row.ActorUserID]; ok {
		row.ActorName = account.DisplayName
	}
	return row
}
