package people

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

const clientInviteTTL = 7 * 24 * time.Hour

// ErrClientAccountOnly is a trainer or a manager who opens a client's link.
var ErrClientAccountOnly = errors.New("this link is for a client account")

// A link that was fine once. Only somebody who holds the link learns this.
var (
	ErrInviteExpired = fmt.Errorf("%w: expired", ErrInviteInvalid)
	ErrInviteUsed    = fmt.Errorf("%w: used", ErrInviteInvalid)
)

// InviteClient makes a link for one client. Only a trainer in their own
// workspace can. The token is returned once and stored as a hash.
func (s *Service) InviteClient(ctx context.Context, userID, clientName string, headers membership.Headers) (port.ClientInvite, string, error) {
	scope, err := s.workspace(ctx, userID, headers)
	if err != nil {
		return port.ClientInvite{}, "", err
	}
	token := newLinkToken()
	invite := port.ClientInvite{
		ID: newID(), FitnessCenterID: scope.FitnessCenterID, BranchID: scope.BranchID, TrainerUserID: scope.UserID,
		ClientName: strings.TrimSpace(clientName), TokenHash: hashCode(token), ExpiresAt: s.now().Add(clientInviteTTL).UTC(),
	}
	if err := s.Workspaces.SaveClientInvite(ctx, invite); err != nil {
		return port.ClientInvite{}, "", err
	}
	return invite, token, nil
}

// ClientInvites lists the trainer's open links, without the tokens.
func (s *Service) ClientInvites(ctx context.Context, userID string, headers membership.Headers) ([]port.ClientInvite, error) {
	scope, err := s.workspace(ctx, userID, headers)
	if err != nil {
		return nil, err
	}
	return s.Workspaces.OpenClientInvites(ctx, scope.FitnessCenterID, scope.UserID, s.now())
}

// RevokeClientInvite stops one link.
func (s *Service) RevokeClientInvite(ctx context.Context, userID, inviteID string, headers membership.Headers) error {
	scope, err := s.workspace(ctx, userID, headers)
	if err != nil {
		return err
	}
	return s.Workspaces.RevokeClientInvite(ctx, scope.FitnessCenterID, scope.UserID, inviteID)
}

// PreviewClientInvite is who the link connects to. It needs no account.
func (s *Service) PreviewClientInvite(ctx context.Context, token string) (port.ClientInvite, error) {
	hash := hashCode(strings.TrimSpace(token))
	invite, err := s.Workspaces.FindClientInvite(ctx, hash, s.now())
	if errors.Is(err, user.ErrNotFound) {
		return port.ClientInvite{}, s.closedInvite(ctx, hash)
	}
	return invite, err
}

// AcceptClientInvite connects the signed-in client to the trainer.
func (s *Service) AcceptClientInvite(ctx context.Context, userID, token string) error {
	account, err := s.Users.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	if account.AccountType != user.AccountClient {
		return ErrClientAccountOnly
	}
	invite, err := s.PreviewClientInvite(ctx, token)
	if err != nil {
		return err
	}
	rows, err := s.Users.Memberships(ctx, userID)
	if err != nil {
		return err
	}
	next := membership.Membership{
		FitnessCenterID: invite.FitnessCenterID, Role: membership.RoleClient, Status: membership.StatusActive, BranchID: invite.BranchID,
	}
	if err := membership.AcceptMembership(toDomain(rows), next); err != nil {
		return err
	}
	trainer, err := s.Centers.FindMember(ctx, invite.FitnessCenterID, invite.TrainerUserID)
	if err != nil {
		return err
	}
	draft := port.MembershipDraft{
		ID: newID(), UserID: userID, FitnessCenterID: invite.FitnessCenterID, Role: string(membership.RoleClient), BranchID: invite.BranchID,
	}
	err = s.Workspaces.AcceptClientInvite(ctx, invite.ID, draft, port.Assignment{
		ID: newID(), FitnessCenterID: invite.FitnessCenterID, BranchID: invite.BranchID,
		ClientUserID: userID, TrainerUserID: invite.TrainerUserID,
		ClientMembershipID: draft.ID, TrainerMembershipID: trainer.MembershipID,
	}, s.now())
	if errors.Is(err, user.ErrNotFound) {
		return s.closedInvite(ctx, hashCode(strings.TrimSpace(token)))
	}
	return err
}

// closedInvite is why a link does not work. A revoked link counts as expired.
func (s *Service) closedInvite(ctx context.Context, hash string) error {
	used, err := s.Workspaces.ClientInviteUsed(ctx, hash)
	switch {
	case errors.Is(err, user.ErrNotFound):
		return ErrInviteInvalid
	case err != nil:
		return err
	case used:
		return ErrInviteUsed
	default:
		return ErrInviteExpired
	}
}

// workspace is not found unless the caller owns the solo center they selected.
func (s *Service) workspace(ctx context.Context, userID string, headers membership.Headers) (membership.Scope, error) {
	actor, err := s.actor(ctx, userID)
	if err != nil {
		return membership.Scope{}, err
	}
	scope, err := membership.Resolve(actor, headers, membership.BodyClaim{})
	if err != nil {
		return membership.Scope{}, err
	}
	owns, err := s.Workspaces.OwnsWorkspace(ctx, scope.FitnessCenterID, userID)
	if err != nil {
		return membership.Scope{}, err
	}
	if !owns || scope.Role != membership.RoleTrainer {
		return membership.Scope{}, user.ErrNotFound
	}
	return scope, nil
}

func newLinkToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
