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
	rows, err := s.db(ctx).Query(ctx, `
		SELECT b.id::text AS id, false, b.starts_at AS at, x.exercise_key, x.exercise_name, x.reps, (x.load_kg * 100)::int, x.position AS position
		FROM session_log_sets x
		JOIN session_logs l ON l.id = x.session_log_id
		JOIN bookings b ON b.id = l.booking_id
		WHERE b.fitness_center_id = $1 AND b.client_user_id = $2 AND b.status = 'completed' AND x.load_kg IS NOT NULL
		UNION ALL
		SELECT l.id::text, true, (p.plan_date + time '12:00') AT TIME ZONE c.timezone, x.exercise_key, x.exercise_name,
		       x.reps, (x.load_kg * 100)::int, x.position
		FROM solo_log_sets x
		JOIN solo_logs l ON l.id = x.solo_log_id
		JOIN solo_plans p ON p.id = l.solo_plan_id
		JOIN fitness_centers c ON c.id = l.fitness_center_id
		WHERE l.fitness_center_id = $1 AND l.client_user_id = $2 AND x.done AND x.load_kg IS NOT NULL
		ORDER BY at, id, position`, centerID, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []training.Set{}
	for rows.Next() {
		var set training.Set
		var position int
		if err := rows.Scan(&set.SessionID, &set.Solo, &set.StartsAt, &set.Key, &set.Name, &set.Reps, &set.Load, &position); err != nil {
			return nil, err
		}
		out = append(out, set)
	}
	return out, rows.Err()
}

func (s *Store) FindProfile(ctx context.Context, centerID, clientID string) (port.TrainingProfile, error) {
	profile := port.TrainingProfile{FitnessCenterID: centerID, ClientUserID: clientID}
	err := s.db(ctx).QueryRow(ctx, `
		SELECT goal, limits, to_char(checked_on, 'YYYY-MM-DD'), updated_by::text, updated_at FROM training_profiles
		WHERE fitness_center_id = $1 AND client_user_id = $2`, centerID, clientID).Scan(
		&profile.Goal, &profile.Limits, &profile.CheckedOn, &profile.UpdatedBy, &profile.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return port.TrainingProfile{}, user.ErrNotFound
	}
	return profile, err
}

func (s *Store) SaveProfile(ctx context.Context, profile port.TrainingProfile) error {
	_, err := s.db(ctx).Exec(ctx, `
		INSERT INTO training_profiles (fitness_center_id, client_user_id, goal, limits, checked_on, updated_by)
		VALUES ($1, $2, $3, $4, $5::text::date, $6)
		ON CONFLICT (fitness_center_id, client_user_id) DO UPDATE
		SET goal = EXCLUDED.goal, limits = EXCLUDED.limits, checked_on = EXCLUDED.checked_on,
		    updated_by = EXCLUDED.updated_by, updated_at = now()`,
		profile.FitnessCenterID, profile.ClientUserID, profile.Goal, profile.Limits, profile.CheckedOn, profile.UpdatedBy)
	return err
}

func (s *Store) DeleteProfile(ctx context.Context, centerID, clientID string) error {
	_, err := s.db(ctx).Exec(ctx, `
		DELETE FROM training_profiles WHERE fitness_center_id = $1 AND client_user_id = $2`, centerID, clientID)
	return err
}
