// Package memory is an in-process store for tests. The server uses Postgres.
package memory

import (
	"context"
	"sync"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/push"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Store holds everything in maps and lists.
type Store struct {
	mu           sync.Mutex
	users        map[string]user.User
	byEmail      map[string]string
	members      map[string][]port.MembershipView
	branches     []port.Branch
	centers      []storedCenter
	invites      []port.Invite
	memberIDs    map[string]string
	assignments  map[string]port.Assignment
	zones        map[string]string
	rules        []port.AvailabilityRule
	exceptions   []port.AvailabilityException
	clock        func() time.Time
	devices      []port.Device
	queue        []port.PushDelivery
	pushSettings map[string]push.Settings
	deletions    []string
	bookings     []port.Booking
	series       []port.Series
	skips        []string
	notices      []port.Notification
	logs         []port.SessionLog
	solos        []port.SoloPlan
	audits       []auditEvent
	policies     map[string]schedule.Policy
	ledger       []port.LedgerEntry
	validUntil   map[string]string
	lowNoticed   map[string]string
	untilNoticed map[string]string
	profiles     map[string]port.TrainingProfile
	owners       map[string]string
	soloLogs     map[string]port.SoloLog
	links        []clientInvite
}

// NewStore is empty.
func NewStore() *Store {
	return &Store{
		users:        map[string]user.User{},
		byEmail:      map[string]string{},
		members:      map[string][]port.MembershipView{},
		memberIDs:    map[string]string{},
		assignments:  map[string]port.Assignment{},
		zones:        map[string]string{},
		policies:     map[string]schedule.Policy{},
		validUntil:   map[string]string{},
		lowNoticed:   map[string]string{},
		untilNoticed: map[string]string{},
		soloLogs:     map[string]port.SoloLog{},
		profiles:     map[string]port.TrainingProfile{},
		owners:       map[string]string{},
	}
}

func (s *Store) Create(_ context.Context, account user.User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registered(account.Email, account.FirebaseID); err != nil {
		return err
	}
	s.users[account.ID] = account
	s.byEmail[account.Email] = account.ID
	return nil
}

func (s *Store) FindByEmail(_ context.Context, email string) (user.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byEmail[email]
	if !ok {
		return user.User{}, user.ErrNotFound
	}
	return s.users[id], nil
}

func (s *Store) FindByID(_ context.Context, id string) (user.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.users[id]
	if !ok {
		return user.User{}, user.ErrNotFound
	}
	return account, nil
}

// Rename changes the name other people see.
func (s *Store) Rename(_ context.Context, id, displayName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.users[id]
	if !ok {
		return user.ErrNotFound
	}
	account.DisplayName = displayName
	s.users[id] = account
	return nil
}

func (s *Store) FindByFirebaseID(_ context.Context, firebaseID string) (user.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if account, ok := s.signedUp(firebaseID); ok {
		return account, nil
	}
	return user.User{}, user.ErrNotFound
}

// LinkFirebase connects an account that has no sign-in yet.
func (s *Store) LinkFirebase(_ context.Context, id, firebaseID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.users[id]
	if !ok || account.FirebaseID != "" {
		return user.ErrNotFound
	}
	account.FirebaseID = firebaseID
	s.users[id] = account
	return nil
}

func (s *Store) signedUp(firebaseID string) (user.User, bool) {
	for _, account := range s.users {
		if firebaseID != "" && account.FirebaseID == firebaseID {
			return account, true
		}
	}
	return user.User{}, false
}

// registered is the unique email and the unique sign-in of the users table.
func (s *Store) registered(email, firebaseID string) error {
	if _, ok := s.signedUp(firebaseID); ok {
		return user.ErrAlreadyRegistered
	}
	if _, ok := s.byEmail[email]; ok {
		return user.ErrEmailInUse
	}
	return nil
}

func (s *Store) Memberships(_ context.Context, userID string) ([]port.MembershipView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]port.MembershipView(nil), s.members[userID]...), nil
}

// PutMemberships is how a test gives an account a center.
func (s *Store) PutMemberships(userID string, rows []port.MembershipView) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.members[userID] = rows
	for _, row := range rows {
		s.memberIDs[memberKey(userID, row.FitnessCenterID)] = userID + ":" + row.FitnessCenterID
	}
}
