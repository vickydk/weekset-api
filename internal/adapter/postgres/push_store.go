package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vickydk/weekset-api/internal/domain/push"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Store) SaveDevice(ctx context.Context, device port.Device) (string, error) {
	var id string
	err := s.Atomic(ctx, func(ctx context.Context) error {
		if _, err := s.db(ctx).Exec(ctx, `DELETE FROM device_tokens WHERE token = $1 AND user_id <> $2`, device.Token, device.UserID); err != nil {
			return err
		}
		return s.db(ctx).QueryRow(ctx, `
			INSERT INTO device_tokens (id, user_id, token, platform, language) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (token) DO UPDATE
			SET user_id = EXCLUDED.user_id, platform = EXCLUDED.platform, language = EXCLUDED.language, updated_at = now()
			RETURNING id::text`, device.ID, device.UserID, device.Token, device.Platform, device.Language).Scan(&id)
	})
	return id, err
}

func (s *Store) RemoveDevice(ctx context.Context, userID, deviceID string) error {
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM device_tokens WHERE id::text = $1 AND user_id = $2`, deviceID, userID)
	if err == nil && tag.RowsAffected() == 0 {
		return user.ErrNotFound
	}
	return err
}

func (s *Store) FindPushSettings(ctx context.Context, userID string) (push.Settings, error) {
	var settings push.Settings
	err := s.db(ctx).QueryRow(ctx, `SELECT requests, changes, reminders FROM notification_settings WHERE user_id = $1`, userID).
		Scan(&settings.Requests, &settings.Changes, &settings.Reminders)
	if errors.Is(err, pgx.ErrNoRows) {
		return push.DefaultSettings, nil
	}
	return settings, err
}

func (s *Store) SavePushSettings(ctx context.Context, userID string, settings push.Settings) error {
	_, err := s.db(ctx).Exec(ctx, `
		INSERT INTO notification_settings (user_id, requests, changes, reminders) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE
		SET requests = EXCLUDED.requests, changes = EXCLUDED.changes, reminders = EXCLUDED.reminders, updated_at = now()`,
		userID, settings.Requests, settings.Changes, settings.Reminders)
	return err
}

func (s *Store) TakeDeliveries(ctx context.Context, limit int, wait time.Duration) ([]port.PushDelivery, error) {
	rows, err := s.db(ctx).Query(ctx, `
		WITH due AS (
			UPDATE push_deliveries SET attempts = attempts + 1, next_attempt_at = now() + $2::interval
			WHERE id IN (
				SELECT id FROM push_deliveries WHERE next_attempt_at <= now()
				ORDER BY next_attempt_at LIMIT $1 FOR UPDATE SKIP LOCKED
			)
			RETURNING id, notification_id, device_id, attempts, created_at
		)
		SELECT due.id, due.attempts, due.created_at, d.token, d.language, n.kind,
		       COALESCE(n.booking_id::text, ''), n.fitness_center_id::text,
		       COALESCE(c.requests, $3), COALESCE(c.changes, $4)
		FROM due
		JOIN device_tokens d ON d.id = due.device_id
		JOIN notifications n ON n.id = due.notification_id
		LEFT JOIN notification_settings c ON c.user_id = d.user_id
		ORDER BY due.id`, limit, wait, push.DefaultSettings.Requests, push.DefaultSettings.Changes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.PushDelivery{}
	for rows.Next() {
		var row port.PushDelivery
		if err := rows.Scan(&row.ID, &row.Attempts, &row.CreatedAt, &row.Device.Token, &row.Device.Language, &row.Kind,
			&row.BookingID, &row.FitnessCenterID, &row.Settings.Requests, &row.Settings.Changes); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) RetryDelivery(ctx context.Context, id int64, wait time.Duration) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE push_deliveries SET next_attempt_at = now() + $2::interval WHERE id = $1`, id, wait)
	return err
}

func (s *Store) FinishDelivery(ctx context.Context, id int64) error {
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM push_deliveries WHERE id = $1`, id)
	return err
}

func (s *Store) DropToken(ctx context.Context, token string) error {
	_, err := s.db(ctx).Exec(ctx, `DELETE FROM device_tokens WHERE token = $1`, token)
	return err
}

// Rename changes the name other people see.
func (s *Store) Rename(ctx context.Context, id, displayName string) error {
	_, err := s.db(ctx).Exec(ctx, `UPDATE users SET display_name = $2, updated_at = now() WHERE id = $1`, id, displayName)
	return err
}

// RequestDeletion keeps the first request of an account.
func (s *Store) RequestDeletion(ctx context.Context, userID string) error {
	_, err := s.db(ctx).Exec(ctx, `INSERT INTO account_deletion_requests (user_id) VALUES ($1) ON CONFLICT (user_id) DO NOTHING`, userID)
	return err
}

// ListExercises is the library in the order it was seeded.
func (s *Store) ListExercises(ctx context.Context) ([]port.Exercise, error) {
	rows, err := s.db(ctx).Query(ctx, `SELECT slug, name, loop_url, poster_url, cue_en, cue_id FROM exercises ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.Exercise{}
	for rows.Next() {
		var row port.Exercise
		if err := rows.Scan(&row.Slug, &row.Name, &row.LoopURL, &row.PosterURL, &row.CueEN, &row.CueID); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
