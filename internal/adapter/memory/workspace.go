package memory

import (
	"context"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

type clientInvite struct {
	port.ClientInvite
	closed bool
	used   bool
}

func (s *Store) CreateWorkspace(_ context.Context, draft port.CenterDraft) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registered(draft.Email, draft.FirebaseID); err != nil {
		return err
	}
	s.users[draft.UserID] = user.User{
		ID: draft.UserID, Email: draft.Email, FirebaseID: draft.FirebaseID, DisplayName: draft.DisplayName, AccountType: user.AccountTrainer,
	}
	s.byEmail[draft.Email] = draft.UserID
	s.members[draft.UserID] = []port.MembershipView{{
		Role: "trainer", Status: "active", FitnessCenterID: draft.CenterID, CenterName: draft.CenterName,
		BranchID: draft.BranchID, BranchName: draft.BranchName,
	}}
	s.memberIDs[memberKey(draft.UserID, draft.CenterID)] = draft.MembershipID
	s.branches = append(s.branches, port.Branch{ID: draft.BranchID, FitnessCenterID: draft.CenterID, Name: draft.BranchName})
	s.zones[draft.CenterID] = draft.Timezone
	s.owners[draft.CenterID] = draft.UserID
	return nil
}

func (s *Store) OwnsWorkspace(_ context.Context, centerID, userID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return userID != "" && s.owners[centerID] == userID, nil
}

func (s *Store) SaveClientInvite(_ context.Context, invite port.ClientInvite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.links = append(s.links, clientInvite{ClientInvite: invite})
	return nil
}

func (s *Store) OpenClientInvites(_ context.Context, centerID, trainerID string, now time.Time) ([]port.ClientInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.ClientInvite{}
	for _, link := range s.links {
		if link.FitnessCenterID == centerID && link.TrainerUserID == trainerID && s.open(link, now) {
			out = append(out, s.linkNamed(link))
		}
	}
	return out, nil
}

func (s *Store) RevokeClientInvite(_ context.Context, centerID, trainerID, inviteID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, link := range s.links {
		if link.ID == inviteID && link.FitnessCenterID == centerID && link.TrainerUserID == trainerID && !link.closed {
			s.links[i].closed = true
			return nil
		}
	}
	return user.ErrNotFound
}

func (s *Store) FindClientInvite(_ context.Context, tokenHash string, now time.Time) (port.ClientInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, link := range s.links {
		if link.TokenHash == tokenHash && s.open(link, now) {
			return s.linkNamed(link), nil
		}
	}
	return port.ClientInvite{}, user.ErrNotFound
}

func (s *Store) ClientInviteUsed(_ context.Context, tokenHash string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, link := range s.links {
		if link.TokenHash == tokenHash {
			return link.used, nil
		}
	}
	return false, user.ErrNotFound
}

func (s *Store) AcceptClientInvite(_ context.Context, inviteID string, draft port.MembershipDraft, assignment port.Assignment, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, link := range s.links {
		if link.ID != inviteID || !s.open(link, now) {
			continue
		}
		s.links[i].closed, s.links[i].used = true, true
		s.members[draft.UserID] = append(s.members[draft.UserID], port.MembershipView{
			Role: "client", Status: "active", FitnessCenterID: draft.FitnessCenterID, CenterName: s.centerNameLocked(draft.FitnessCenterID),
			BranchID: draft.BranchID, BranchName: s.branchNameLocked(draft.BranchID), TrainerUserID: assignment.TrainerUserID,
		})
		s.memberIDs[memberKey(draft.UserID, draft.FitnessCenterID)] = draft.ID
		s.assignments[memberKey(assignment.ClientUserID, assignment.FitnessCenterID)] = assignment
		return nil
	}
	return user.ErrNotFound
}

// open is false for a used, revoked, or expired link, and when the trainer is
// no longer active. The caller holds the lock.
func (s *Store) open(link clientInvite, now time.Time) bool {
	if link.closed || !link.ExpiresAt.After(now) {
		return false
	}
	for _, row := range s.members[link.TrainerUserID] {
		if row.FitnessCenterID == link.FitnessCenterID && row.Role == "trainer" && row.Status == "active" {
			return true
		}
	}
	return false
}

func (s *Store) linkNamed(link clientInvite) port.ClientInvite {
	out := link.ClientInvite
	out.TrainerName = s.users[link.TrainerUserID].DisplayName
	for _, row := range s.members[link.TrainerUserID] {
		if row.FitnessCenterID == link.FitnessCenterID {
			out.CenterName = row.CenterName
		}
	}
	return out
}
