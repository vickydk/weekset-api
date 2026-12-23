package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Store) CreateWorkspace(ctx context.Context, draft port.CenterDraft) error {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, account_type)
		VALUES ($1, $2, $3, $4, 'trainer')`, draft.UserID, draft.Email, draft.PasswordHash, draft.DisplayName)
	if isUnique(err) {
		return user.ErrEmailInUse
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fitness_centers (id, name, timezone, kind, owner_user_id)
		VALUES ($1, $2, $3, 'solo_trainer', $4)`, draft.CenterID, draft.CenterName, draft.Timezone, draft.UserID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO branches (id, fitness_center_id, name) VALUES ($1, $2, $3)`,
		draft.BranchID, draft.CenterID, draft.BranchName)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO memberships (id, user_id, fitness_center_id, role, status, branch_id)
		VALUES ($1, $2, $3, 'trainer', 'active', $4)`, draft.MembershipID, draft.UserID, draft.CenterID, draft.BranchID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) OwnsWorkspace(ctx context.Context, centerID, userID string) (bool, error) {
	var owns bool
	err := s.db(ctx).QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM fitness_centers
		               WHERE id = $1 AND kind = 'solo_trainer' AND owner_user_id = $2)`, centerID, userID).Scan(&owns)
	return owns, err
}

func (s *Store) SaveClientInvite(ctx context.Context, invite port.ClientInvite) error {
	_, err := s.db(ctx).Exec(ctx, `
		INSERT INTO client_invites (id, fitness_center_id, branch_id, trainer_user_id, client_name, token_hash, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		invite.ID, invite.FitnessCenterID, invite.BranchID, invite.TrainerUserID, invite.ClientName, invite.TokenHash, invite.ExpiresAt)
	return err
}

// The trainer must still be active, so a link stops when they leave.
const openInvites = `
	SELECT i.id::text, i.fitness_center_id::text, i.branch_id::text, i.trainer_user_id::text,
	       u.display_name, c.name, i.client_name, i.expires_at
	FROM client_invites i
	JOIN users u ON u.id = i.trainer_user_id
	JOIN fitness_centers c ON c.id = i.fitness_center_id
	JOIN memberships m ON m.user_id = i.trainer_user_id AND m.fitness_center_id = i.fitness_center_id
	                  AND m.role = 'trainer' AND m.status = 'active'
	WHERE i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > $1`

func scanClientInvite(row pgx.Row) (port.ClientInvite, error) {
	var invite port.ClientInvite
	err := row.Scan(&invite.ID, &invite.FitnessCenterID, &invite.BranchID, &invite.TrainerUserID,
		&invite.TrainerName, &invite.CenterName, &invite.ClientName, &invite.ExpiresAt)
	return invite, err
}

func (s *Store) OpenClientInvites(ctx context.Context, centerID, trainerID string, now time.Time) ([]port.ClientInvite, error) {
	rows, err := s.db(ctx).Query(ctx, openInvites+` AND i.fitness_center_id = $2 AND i.trainer_user_id = $3 ORDER BY i.created_at`,
		now, centerID, trainerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.ClientInvite{}
	for rows.Next() {
		invite, err := scanClientInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, invite)
	}
	return out, rows.Err()
}

func (s *Store) RevokeClientInvite(ctx context.Context, centerID, trainerID, inviteID string) error {
	tag, err := s.db(ctx).Exec(ctx, `
		UPDATE client_invites SET revoked_at = now()
		WHERE id::text = $1 AND fitness_center_id = $2 AND trainer_user_id = $3 AND accepted_at IS NULL AND revoked_at IS NULL`,
		inviteID, centerID, trainerID)
	if err == nil && tag.RowsAffected() == 0 {
		return user.ErrNotFound
	}
	return err
}

func (s *Store) FindClientInvite(ctx context.Context, tokenHash string, now time.Time) (port.ClientInvite, error) {
	invite, err := scanClientInvite(s.db(ctx).QueryRow(ctx, openInvites+` AND i.token_hash = $2`, now, tokenHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return port.ClientInvite{}, user.ErrNotFound
	}
	return invite, err
}

func (s *Store) ClientInviteUsed(ctx context.Context, tokenHash string) (bool, error) {
	var used bool
	err := s.db(ctx).QueryRow(ctx, `SELECT accepted_at IS NOT NULL FROM client_invites WHERE token_hash = $1`, tokenHash).Scan(&used)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, user.ErrNotFound
	}
	return used, err
}

func (s *Store) AcceptClientInvite(ctx context.Context, inviteID string, draft port.MembershipDraft, assignment port.Assignment, now time.Time) error {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The update locks the link, so two people cannot use it.
	tag, err := tx.Exec(ctx, `
		UPDATE client_invites SET accepted_at = $2, accepted_user_id = $3
		WHERE id = $1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > $2`, inviteID, now, draft.UserID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return user.ErrNotFound
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO memberships (id, user_id, fitness_center_id, role, status, branch_id)
		VALUES ($1, $2, $3, 'client', 'active', $4)`, draft.ID, draft.UserID, draft.FitnessCenterID, draft.BranchID)
	if err != nil {
		return membershipConflict(err, "client")
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO trainer_assignments (
			id, fitness_center_id, branch_id, client_user_id, trainer_user_id, client_membership_id, trainer_membership_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		assignment.ID, assignment.FitnessCenterID, assignment.BranchID, assignment.ClientUserID, assignment.TrainerUserID,
		assignment.ClientMembershipID, assignment.TrainerMembershipID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
