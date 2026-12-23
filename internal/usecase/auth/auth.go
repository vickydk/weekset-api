// Package auth connects a Firebase sign-in to a Weekset account. Firebase knows
// who the person is. Weekset knows what they may open.
package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Service signs people up and in. It does not open a menu.
type Service struct {
	Users    port.UserRepository
	Verifier port.TokenVerifier
}

// Profile is GET /v1/me.
type Profile struct {
	ID          string
	Email       string
	DisplayName string
	AccountType user.AccountType
	Memberships []port.MembershipView
}

// SignupInput is a client, trainer, or manager. A center uses another route.
// The email comes from the token.
type SignupInput struct {
	IDToken     string
	DisplayName string
	AccountType user.AccountType
}

// Signup creates the account and no membership.
func (s *Service) Signup(ctx context.Context, in SignupInput) (Profile, error) {
	if !user.ValidAccountType(in.AccountType) {
		return Profile{}, fmt.Errorf("account type")
	}
	person, err := s.Newcomer(ctx, in.IDToken)
	if err != nil {
		return Profile{}, err
	}
	account := user.User{
		ID:          newID(),
		Email:       person.Email,
		FirebaseID:  person.FirebaseID,
		DisplayName: strings.TrimSpace(in.DisplayName),
		AccountType: in.AccountType,
	}
	if err := s.Users.Create(ctx, account); err != nil {
		return Profile{}, err
	}
	return s.profile(ctx, account)
}

// Newcomer is a signed-in person without an account. Every route that creates
// an account starts here.
func (s *Service) Newcomer(ctx context.Context, idToken string) (port.Identity, error) {
	person, err := s.identity(ctx, idToken)
	if err != nil {
		return port.Identity{}, err
	}
	_, err = s.account(ctx, person)
	switch {
	case err == nil:
		return port.Identity{}, user.ErrAlreadyRegistered
	case !errors.Is(err, user.ErrNoAccount):
		return port.Identity{}, err
	case person.Email == "":
		return port.Identity{}, user.ErrNoEmail
	}
	return person, nil
}

// Login returns the account of a signed-in person, or ErrNoAccount.
func (s *Service) Login(ctx context.Context, idToken string) (Profile, error) {
	person, err := s.identity(ctx, idToken)
	if err != nil {
		return Profile{}, err
	}
	account, err := s.account(ctx, person)
	if err != nil {
		return Profile{}, err
	}
	return s.profile(ctx, account)
}

// Subject is the user id behind a request.
func (s *Service) Subject(ctx context.Context, idToken string) (string, error) {
	person, err := s.identity(ctx, idToken)
	if err != nil {
		return "", err
	}
	account, err := s.Users.FindByFirebaseID(ctx, person.FirebaseID)
	if errors.Is(err, user.ErrNotFound) {
		return "", user.ErrUnauthorized
	}
	return account.ID, err
}

// Me is the signed-in account and its memberships.
func (s *Service) Me(ctx context.Context, userID string) (Profile, error) {
	account, err := s.Users.FindByID(ctx, userID)
	if err != nil {
		return Profile{}, user.ErrUnauthorized
	}
	return s.profile(ctx, account)
}

// Rename changes the caller's own name. The email stays as it was registered.
func (s *Service) Rename(ctx context.Context, userID, displayName string) error {
	account, err := s.Users.FindByID(ctx, userID)
	if err != nil {
		return user.ErrUnauthorized
	}
	return s.Users.Rename(ctx, account.ID, strings.TrimSpace(displayName))
}

// RequestDeletion works for every kind of account. A person answers it.
func (s *Service) RequestDeletion(ctx context.Context, userID string) error {
	account, err := s.Users.FindByID(ctx, userID)
	if err != nil {
		return user.ErrUnauthorized
	}
	return s.Users.RequestDeletion(ctx, account.ID)
}

func (s *Service) identity(ctx context.Context, idToken string) (port.Identity, error) {
	person, err := s.Verifier.Verify(ctx, idToken)
	if err != nil {
		return port.Identity{}, err
	}
	if person.FirebaseID == "" {
		return port.Identity{}, user.ErrUnauthorized
	}
	person.Email = strings.ToLower(strings.TrimSpace(person.Email))
	return person, nil
}

// account finds the person. An account from before Firebase has no sign-in. It
// is connected only when Firebase confirmed that the email is theirs.
func (s *Service) account(ctx context.Context, person port.Identity) (user.User, error) {
	account, err := s.Users.FindByFirebaseID(ctx, person.FirebaseID)
	if err == nil || !errors.Is(err, user.ErrNotFound) {
		return account, err
	}
	if !person.EmailVerified || person.Email == "" {
		return user.User{}, user.ErrNoAccount
	}
	account, err = s.Users.FindByEmail(ctx, person.Email)
	if errors.Is(err, user.ErrNotFound) || err == nil && account.FirebaseID != "" {
		return user.User{}, user.ErrNoAccount
	}
	if err != nil {
		return user.User{}, err
	}
	if err := s.Users.LinkFirebase(ctx, account.ID, person.FirebaseID); err != nil {
		if errors.Is(err, user.ErrNotFound) {
			return user.User{}, user.ErrNoAccount
		}
		return user.User{}, err
	}
	account.FirebaseID = person.FirebaseID
	return account, nil
}

func (s *Service) profile(ctx context.Context, account user.User) (Profile, error) {
	rows, err := s.Users.Memberships(ctx, account.ID)
	if err != nil {
		return Profile{}, err
	}
	if rows == nil {
		rows = []port.MembershipView{}
	}
	return Profile{
		ID:          account.ID,
		Email:       account.Email,
		DisplayName: account.DisplayName,
		AccountType: account.AccountType,
		Memberships: rows,
	}, nil
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
