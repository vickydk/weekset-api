package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/training"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Store) SaveSolo(ctx context.Context, plan port.SoloPlan, replaceLogged bool) (string, error) {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	// The plan keeps its id, so a result stays with it.
	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO solo_plans (id, fitness_center_id, branch_id, client_user_id, trainer_user_id, plan_date)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (fitness_center_id, client_user_id, plan_date) DO UPDATE
		SET branch_id = EXCLUDED.branch_id, trainer_user_id = EXCLUDED.trainer_user_id, updated_at = now()
		RETURNING id::text`,
		plan.ID, plan.FitnessCenterID, plan.BranchID, plan.ClientUserID, plan.TrainerUserID, plan.PlanDate).Scan(&id)
	if err != nil {
		return "", err
	}
	if !replaceLogged {
		var logged bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM solo_logs WHERE solo_plan_id = $1)`, id).Scan(&logged); err != nil {
			return "", err
		}
		if logged {
			return "", schedule.ErrSoloLogged
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM solo_plan_items WHERE solo_plan_id = $1`, id); err != nil {
		return "", err
	}
	for i, item := range plan.Items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO solo_plan_items (id, solo_plan_id, exercise_id, custom_name, fitness_center_id, branch_id, position, sets, reps, rest_seconds)
			VALUES (gen_random_uuid(), $1, (SELECT id FROM exercises WHERE slug = $8), NULLIF($9, ''), $2, $3, $4, $5, $6, $7)`,
			id, plan.FitnessCenterID, plan.BranchID, i, item.Sets, item.Reps, item.RestSeconds, item.Slug, item.CustomName); err != nil {
			return "", err
		}
	}
	return id, tx.Commit(ctx)
}

const soloPlans = `
	SELECT p.id::text, p.fitness_center_id::text, p.branch_id::text, p.client_user_id::text, p.trainer_user_id::text,
	       to_char(p.plan_date, 'YYYY-MM-DD'), EXISTS (SELECT 1 FROM solo_logs l WHERE l.solo_plan_id = p.id),
	       EXISTS (SELECT 1 FROM solo_logs l WHERE l.solo_plan_id = p.id AND l.finished_at IS NOT NULL)
	FROM solo_plans p WHERE p.fitness_center_id = $1 `

func (s *Store) solos(ctx context.Context, where string, args ...any) ([]port.SoloPlan, error) {
	rows, err := s.db(ctx).Query(ctx, soloPlans+where+` ORDER BY p.plan_date`, args...)
	if err != nil {
		return nil, err
	}
	plans, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (port.SoloPlan, error) {
		var plan port.SoloPlan
		err := row.Scan(&plan.ID, &plan.FitnessCenterID, &plan.BranchID, &plan.ClientUserID, &plan.TrainerUserID, &plan.PlanDate, &plan.Logged, &plan.Finished)
		return plan, err
	})
	if err != nil {
		return nil, err
	}
	for i := range plans {
		rows, err := s.db(ctx).Query(ctx, `
			SELECT COALESCE(e.slug, ''), COALESCE(x.custom_name, ''), x.sets, x.reps, x.rest_seconds
			FROM solo_plan_items x LEFT JOIN exercises e ON e.id = x.exercise_id
			WHERE x.solo_plan_id = $1 ORDER BY x.position`, plans[i].ID)
		if err != nil {
			return nil, err
		}
		plans[i].Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (port.SoloItem, error) {
			var item port.SoloItem
			err := row.Scan(&item.Slug, &item.CustomName, &item.Sets, &item.Reps, &item.RestSeconds)
			return item, err
		})
		if err != nil {
			return nil, err
		}
	}
	return plans, nil
}

func (s *Store) oneSolo(ctx context.Context, where string, args ...any) (port.SoloPlan, error) {
	plans, err := s.solos(ctx, where, args...)
	if err != nil {
		return port.SoloPlan{}, err
	}
	if len(plans) == 0 {
		return port.SoloPlan{}, user.ErrNotFound
	}
	return plans[0], nil
}

func (s *Store) FindSolo(ctx context.Context, centerID, clientID, planDate string) (port.SoloPlan, error) {
	return s.oneSolo(ctx, `AND p.client_user_id = $2 AND p.plan_date = $3::text::date`, centerID, clientID, planDate)
}

func (s *Store) FindSoloByID(ctx context.Context, centerID, planID string) (port.SoloPlan, error) {
	return s.oneSolo(ctx, `AND p.id::text = $2`, centerID, planID)
}

func (s *Store) ListSolos(ctx context.Context, centerID, clientID, from, to string) ([]port.SoloPlan, error) {
	return s.solos(ctx, `AND p.client_user_id = $2 AND p.plan_date BETWEEN $3::text::date AND $4::text::date`, centerID, clientID, from, to)
}

func (s *Store) DeleteSolo(ctx context.Context, centerID, planID string) error {
	tag, err := s.db(ctx).Exec(ctx, `
		DELETE FROM solo_plans p WHERE p.fitness_center_id = $1 AND p.id = $2
		  AND NOT EXISTS (SELECT 1 FROM solo_logs l WHERE l.solo_plan_id = p.id)`, centerID, planID)
	if err == nil && tag.RowsAffected() == 0 {
		return schedule.ErrSoloLogged
	}
	return err
}

func (s *Store) SaveSoloLog(ctx context.Context, log port.SoloLog, notice port.Notification) error {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The plan row is the lock. Two saves of one day run one by one.
	var clientID string
	err = tx.QueryRow(ctx, `SELECT client_user_id::text FROM solo_plans WHERE id = $1 AND fitness_center_id = $2 FOR UPDATE`,
		log.PlanID, log.FitnessCenterID).Scan(&clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return user.ErrNotFound
	}
	if err != nil {
		return err
	}
	var finished bool
	err = tx.QueryRow(ctx, `SELECT finished_at IS NOT NULL FROM solo_logs WHERE solo_plan_id = $1`, log.PlanID).Scan(&finished)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var id string
	err = tx.QueryRow(ctx, `
		INSERT INTO solo_logs (id, solo_plan_id, fitness_center_id, client_user_id, note, finished_at)
		VALUES ($1, $2, $3, $4, $5, CASE WHEN $6 THEN now() END)
		ON CONFLICT (solo_plan_id) DO UPDATE
		SET note = EXCLUDED.note, finished_at = COALESCE(solo_logs.finished_at, EXCLUDED.finished_at), updated_at = now()
		RETURNING id::text`, log.ID, log.PlanID, log.FitnessCenterID, clientID, log.Note, log.Finished).Scan(&id)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM solo_log_sets WHERE solo_log_id = $1`, id); err != nil {
		return err
	}
	for i, set := range log.Sets {
		if _, err := tx.Exec(ctx, `
			INSERT INTO solo_log_sets (solo_log_id, position, exercise_name, exercise_key, reps, load_kg, done)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, '')::numeric, $7)`,
			id, i, set.ExerciseName, training.Key(set.ExerciseName), set.Reps, set.Load, set.Done); err != nil {
			return err
		}
	}
	if log.Finished && !finished {
		_, err := tx.Exec(ctx, `
			INSERT INTO notifications (id, fitness_center_id, user_id, kind, client_user_id) VALUES ($1, $2, $3, $4, $5)`,
			notice.ID, notice.FitnessCenterID, notice.UserID, notice.Kind, notice.ClientUserID)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) FindSoloLog(ctx context.Context, centerID, planID string) (port.SoloLog, error) {
	log := port.SoloLog{PlanID: planID, FitnessCenterID: centerID}
	err := s.db(ctx).QueryRow(ctx, `
		SELECT id::text, note, finished_at IS NOT NULL, updated_at FROM solo_logs
		WHERE fitness_center_id = $1 AND solo_plan_id = $2`, centerID, planID).Scan(&log.ID, &log.Note, &log.Finished, &log.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return port.SoloLog{}, user.ErrNotFound
	}
	if err != nil {
		return port.SoloLog{}, err
	}
	rows, err := s.db(ctx).Query(ctx, `
		SELECT exercise_name, reps, COALESCE(trim_scale(load_kg)::text, ''), done FROM solo_log_sets
		WHERE solo_log_id = $1 ORDER BY position`, log.ID)
	if err != nil {
		return port.SoloLog{}, err
	}
	log.Sets, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (port.SoloSet, error) {
		var set port.SoloSet
		err := row.Scan(&set.ExerciseName, &set.Reps, &set.Load, &set.Done)
		return set, err
	})
	return log, err
}
