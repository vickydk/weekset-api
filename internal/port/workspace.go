package port

import (
	"context"
	"time"
)

// ClientInvite is one link that connects one client to one trainer.
type ClientInvite struct {
	ID              string
	FitnessCenterID string
	BranchID        string
	TrainerUserID   string
	TrainerName     string
	CenterName      string
	ClientName      string
	TokenHash       string
	ExpiresAt       time.Time
}

// WorkspaceStore keeps a trainer who works without a club, and their links.
type WorkspaceStore interface {
	// CreateWorkspace writes the trainer, a solo_trainer center they own, one
	// branch, and the membership in one transaction.
	CreateWorkspace(ctx context.Context, draft CenterDraft) error
	OwnsWorkspace(ctx context.Context, centerID, userID string) (bool, error)
	SaveClientInvite(ctx context.Context, invite ClientInvite) error
	// OpenClientInvites leaves out accepted, revoked, and expired links.
	OpenClientInvites(ctx context.Context, centerID, trainerID string, now time.Time) ([]ClientInvite, error)
	RevokeClientInvite(ctx context.Context, centerID, trainerID, inviteID string) error
	// FindClientInvite returns user.ErrNotFound unless the link is still open.
	FindClientInvite(ctx context.Context, tokenHash string, now time.Time) (ClientInvite, error)
	// ClientInviteUsed reports whether a link that is no longer open was used. An
	// unknown link returns user.ErrNotFound.
	ClientInviteUsed(ctx context.Context, tokenHash string) (bool, error)
	// AcceptClientInvite writes the membership and the assignment together. It
	// returns user.ErrNotFound when the link was used or revoked meanwhile.
	AcceptClientInvite(ctx context.Context, inviteID string, draft MembershipDraft, assignment Assignment, now time.Time) error
}
