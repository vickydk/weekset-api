package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Store is the Postgres store.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore opens a pool. The caller closes it.
func NewStore(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

// Ping reports whether the database answers.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// Close releases the pool.
func (s *Store) Close() {
	s.pool.Close()
}

func (s *Store) Create(ctx context.Context, account user.User) error {
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO users (id, email, firebase_id, display_name, account_type)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5)`,
		account.ID, account.Email, account.FirebaseID, account.DisplayName, account.AccountType)
	return accountError(err)
}

func (s *Store) FindByFirebaseID(ctx context.Context, firebaseID string) (user.User, error) {
	return s.find(ctx, `SELECT id, email, COALESCE(firebase_id, ''), display_name, account_type FROM users WHERE firebase_id = $1`, firebaseID)
}

func (s *Store) FindByEmail(ctx context.Context, email string) (user.User, error) {
	return s.find(ctx, `SELECT id, email, COALESCE(firebase_id, ''), display_name, account_type FROM users WHERE lower(email) = lower($1)`, email)
}

func (s *Store) FindByID(ctx context.Context, id string) (user.User, error) {
	return s.find(ctx, `SELECT id, email, COALESCE(firebase_id, ''), display_name, account_type FROM users WHERE id = $1`, id)
}

func (s *Store) find(ctx context.Context, sql string, arg any) (user.User, error) {
	var account user.User
	err := s.db(ctx).QueryRow(ctx, sql, arg).Scan(&account.ID, &account.Email, &account.FirebaseID, &account.DisplayName, &account.AccountType)
	if errors.Is(err, pgx.ErrNoRows) {
		return user.User{}, user.ErrNotFound
	}
	return account, err
}

// LinkFirebase connects an account that has no sign-in yet.
func (s *Store) LinkFirebase(ctx context.Context, id, firebaseID string) error {
	tag, err := s.db(ctx).Exec(ctx, `UPDATE users SET firebase_id = $2, updated_at = now() WHERE id = $1 AND firebase_id IS NULL`, id, firebaseID)
	if isUnique(err) || err == nil && tag.RowsAffected() == 0 {
		return user.ErrNotFound
	}
	return err
}

func (s *Store) Memberships(ctx context.Context, userID string) ([]port.MembershipView, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT m.id, m.role, m.status, m.fitness_center_id, c.name,
		       COALESCE(m.branch_id::text, ''), COALESCE(b.name, ''),
		       COALESCE(ta.trainer_user_id::text, '')
		FROM memberships m
		JOIN fitness_centers c ON c.id = m.fitness_center_id
		LEFT JOIN branches b ON b.id = m.branch_id
		LEFT JOIN trainer_assignments ta
		  ON ta.fitness_center_id = m.fitness_center_id AND ta.client_user_id = m.user_id
		WHERE m.user_id = $1
		ORDER BY c.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []port.MembershipView
	var membershipIDs []string
	for rows.Next() {
		var id string
		var row port.MembershipView
		if err := rows.Scan(&id, &row.Role, &row.Status, &row.FitnessCenterID, &row.CenterName, &row.BranchID, &row.BranchName, &row.TrainerUserID); err != nil {
			return nil, err
		}
		row.Branches = []port.BranchView{}
		out = append(out, row)
		membershipIDs = append(membershipIDs, id)
	}
	if out == nil {
		out = []port.MembershipView{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, id := range membershipIDs {
		var branches []port.BranchView
		var err error
		if out[i].Role == "center_admin" {
			listed, listErr := s.ListBranches(ctx, out[i].FitnessCenterID)
			err = listErr
			branches = make([]port.BranchView, 0, len(listed))
			for _, branch := range listed {
				branches = append(branches, port.BranchView{ID: branch.ID, Name: branch.Name})
			}
		} else {
			branches, err = s.managerBranches(ctx, id)
		}
		if err != nil {
			return nil, err
		}
		out[i].Branches = branches
	}
	return out, nil
}

func (s *Store) managerBranches(ctx context.Context, membershipID string) ([]port.BranchView, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT b.id, b.name
		FROM manager_branches mb
		JOIN branches b ON b.id = mb.branch_id
		WHERE mb.membership_id = $1
		ORDER BY b.name`, membershipID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.BranchView{}
	for rows.Next() {
		var branch port.BranchView
		if err := rows.Scan(&branch.ID, &branch.Name); err != nil {
			return nil, err
		}
		out = append(out, branch)
	}
	return out, rows.Err()
}

// accountError names the unique value that is already there.
func accountError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return err
	}
	if pgErr.ConstraintName == "users_firebase_id_key" {
		return user.ErrAlreadyRegistered
	}
	return user.ErrEmailInUse
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
