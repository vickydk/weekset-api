package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/vickydk/weekset-api/internal/domain/training"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Store) LoggedSets(ctx context.Context, centerID, clientID string) ([]training.Set, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT b.id::text, b.starts_at, x.exercise_key, x.exercise_name, x.reps, (x.load_kg * 100)::int
		FROM session_log_sets x
		JOIN session_logs l ON l.id = x.session_log_id
		JOIN bookings b ON b.id = l.booking_id
		WHERE b.fitness_center_id = $1 AND b.client_user_id = $2 AND b.status = 'completed' AND x.load_kg IS NOT NULL
		ORDER BY b.starts_at, b.id, x.position`, centerID, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []training.Set{}
	for rows.Next() {
		var set training.Set
		if err := rows.Scan(&set.BookingID, &set.StartsAt, &set.Key, &set.Name, &set.Reps, &set.Load); err != nil {
			return nil, err
		}
		out = append(out, set)
	}
	return out, rows.Err()
}

func (s *Store) FindProfile(ctx context.Context, centerID, clientID string) (port.TrainingProfile, error) {
	profile := port.TrainingProfile{FitnessCenterID: centerID, ClientUserID: clientID}
	err := s.pool.QueryRow(ctx, `
		SELECT goal, limits, to_char(checked_on, 'YYYY-MM-DD'), updated_by::text, updated_at FROM training_profiles
		WHERE fitness_center_id = $1 AND client_user_id = $2`, centerID, clientID).Scan(
		&profile.Goal, &profile.Limits, &profile.CheckedOn, &profile.UpdatedBy, &profile.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return port.TrainingProfile{}, user.ErrNotFound
	}
	return profile, err
}

func (s *Store) SaveProfile(ctx context.Context, profile port.TrainingProfile) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO training_profiles (fitness_center_id, client_user_id, goal, limits, checked_on, updated_by)
		VALUES ($1, $2, $3, $4, $5::text::date, $6)
		ON CONFLICT (fitness_center_id, client_user_id) DO UPDATE
		SET goal = EXCLUDED.goal, limits = EXCLUDED.limits, checked_on = EXCLUDED.checked_on,
		    updated_by = EXCLUDED.updated_by, updated_at = now()`,
		profile.FitnessCenterID, profile.ClientUserID, profile.Goal, profile.Limits, profile.CheckedOn, profile.UpdatedBy)
	return err
}

func (s *Store) DeleteProfile(ctx context.Context, centerID, clientID string) error {
	_, err := s.pool.Exec(ctx, `
		DELETE FROM training_profiles WHERE fitness_center_id = $1 AND client_user_id = $2`, centerID, clientID)
	return err
}
