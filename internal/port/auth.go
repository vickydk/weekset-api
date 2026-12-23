// Package port holds the outbound interfaces the use cases call.
package port

import (
	"context"

	"github.com/vickydk/weekset-api/internal/domain/user"
)

// MembershipView is one row of GET /v1/me.
type MembershipView struct {
	Role            string
	Status          string
	FitnessCenterID string
	CenterName      string
	BranchID        string
	BranchName      string
	Branches        []BranchView
	TrainerUserID   string
}

// BranchView is one branch a manager covers, or the center's branch list.
type BranchView struct {
	ID   string
	Name string
}

// UserRepository stores accounts.
type UserRepository interface {
	Create(ctx context.Context, account user.User) error
	FindByFirebaseID(ctx context.Context, firebaseID string) (user.User, error)
	FindByEmail(ctx context.Context, email string) (user.User, error)
	FindByID(ctx context.Context, id string) (user.User, error)
	// LinkFirebase connects an account that has no sign-in yet. It returns
	// ErrNotFound when the account already has one.
	LinkFirebase(ctx context.Context, id, firebaseID string) error
	Rename(ctx context.Context, id, displayName string) error
	Memberships(ctx context.Context, userID string) ([]MembershipView, error)
	// RequestDeletion notes that the person wants the account deleted. A second
	// request changes nothing.
	RequestDeletion(ctx context.Context, userID string) error
}

// Identity is what a checked sign-in token says about a person.
type Identity struct {
	FirebaseID    string
	Email         string
	EmailVerified bool
}

// TokenVerifier checks a Firebase ID token. It returns user.ErrUnauthorized for
// a bad token and user.ErrSignInUnavailable when it could not check.
type TokenVerifier interface {
	Verify(ctx context.Context, idToken string) (Identity, error)
}
