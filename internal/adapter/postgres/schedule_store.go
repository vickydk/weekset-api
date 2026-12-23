package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/training"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Store) ReplaceRules(ctx context.Context, centerID, branchID, trainerID string, rules []port.AvailabilityRule) error {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM availability_rules WHERE fitness_center_id = $1 AND trainer_user_id = $2`, centerID, trainerID); err != nil {
		return err
	}
	for _, rule := range rules {
		_, err := tx.Exec(ctx, `
			INSERT INTO availability_rules (id, fitness_center_id, branch_id, trainer_user_id, weekday, local_start, local_end)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			rule.ID, centerID, branchID, trainerID, rule.Weekday, rule.LocalStart, rule.LocalEnd)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) ListRules(ctx context.Context, centerID, trainerID string) ([]port.AvailabilityRule, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT id::text, fitness_center_id::text, branch_id::text, trainer_user_id::text, weekday, local_start::text, local_end::text
		FROM availability_rules WHERE fitness_center_id = $1 AND trainer_user_id = $2
		ORDER BY weekday, local_start`, centerID, trainerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.AvailabilityRule{}
	for rows.Next() {
		var rule port.AvailabilityRule
		if err := rows.Scan(&rule.ID, &rule.FitnessCenterID, &rule.BranchID, &rule.TrainerUserID, &rule.Weekday, &rule.LocalStart, &rule.LocalEnd); err != nil {
			return nil, err
		}
		rule.LocalStart = clockText(rule.LocalStart)
		rule.LocalEnd = clockText(rule.LocalEnd)
		out = append(out, rule)
	}
	return out, rows.Err()
}

func (s *Store) AddException(ctx context.Context, exception port.AvailabilityException) error {
	_, err := s.db(ctx).Exec(ctx, `
		INSERT INTO availability_exceptions (id, fitness_center_id, branch_id, trainer_user_id, starts_at, ends_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		exception.ID, exception.FitnessCenterID, exception.BranchID, exception.TrainerUserID, exception.StartsAt, exception.EndsAt)
	return err
}

func (s *Store) DeleteException(ctx context.Context, trainerID, exceptionID string) error {
	tag, err := s.db(ctx).Exec(ctx, `DELETE FROM availability_exceptions WHERE id = $1 AND trainer_user_id = $2`, exceptionID, trainerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return user.ErrNotFound
	}
	return nil
}

func (s *Store) ListExceptions(ctx context.Context, centerID, trainerID string, from, to time.Time) ([]port.AvailabilityException, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT id::text, fitness_center_id::text, branch_id::text, trainer_user_id::text, starts_at, ends_at
		FROM availability_exceptions
		WHERE fitness_center_id = $1 AND trainer_user_id = $2 AND starts_at < $4 AND ends_at > $3
		ORDER BY starts_at`, centerID, trainerID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.AvailabilityException{}
	for rows.Next() {
		var exception port.AvailabilityException
		if err := rows.Scan(&exception.ID, &exception.FitnessCenterID, &exception.BranchID, &exception.TrainerUserID, &exception.StartsAt, &exception.EndsAt); err != nil {
			return nil, err
		}
		out = append(out, exception)
	}
	return out, rows.Err()
}

func (s *Store) ListHeld(ctx context.Context, centerID, trainerID string, from, to time.Time) ([]port.HeldHour, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT starts_at, ends_at FROM bookings
		WHERE fitness_center_id = $1 AND trainer_user_id = $2
		  AND status IN ('requested', 'confirmed')
		  AND starts_at < $4 AND ends_at > $3
		UNION ALL
		SELECT mv.starts_at, mv.ends_at FROM booking_moves mv JOIN bookings b ON b.id = mv.booking_id
		WHERE b.fitness_center_id = $1 AND mv.trainer_user_id = $2 AND mv.expires_at > now()
		  AND mv.starts_at < $4 AND mv.ends_at > $3`, centerID, trainerID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.HeldHour{}
	for rows.Next() {
		var hour port.HeldHour
		if err := rows.Scan(&hour.StartsAt, &hour.EndsAt); err != nil {
			return nil, err
		}
		out = append(out, hour)
	}
	return out, rows.Err()
}

func (s *Store) CenterZone(ctx context.Context, centerID string) (string, error) {
	var zone string
	err := s.db(ctx).QueryRow(ctx, `SELECT timezone FROM fitness_centers WHERE id = $1`, centerID).Scan(&zone)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", user.ErrNotFound
	}
	return zone, err
}

func (s *Store) AssignedTrainer(ctx context.Context, centerID, clientUserID string) (string, string, error) {
	var trainerID, branchID string
	err := s.db(ctx).QueryRow(ctx, `
		SELECT trainer_user_id::text, branch_id::text FROM trainer_assignments
		WHERE fitness_center_id = $1 AND client_user_id = $2`, centerID, clientUserID).Scan(&trainerID, &branchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", user.ErrNotFound
	}
	return trainerID, branchID, err
}

func clockText(value string) string {
	if len(value) >= 5 {
		return value[:5]
	}
	return value
}

func (s *Store) InsertBooking(ctx context.Context, booking port.Booking) error {
	return s.withTrainer(ctx, booking.TrainerUserID, func(tx pgx.Tx) error { return insertBooking(ctx, tx, booking) })
}

// withTrainer runs one change that takes an hour. Two of them for one trainer
// run one by one, so an hour held by a waiting move cannot be booked between a
// check and a write.
func (s *Store) withTrainer(ctx context.Context, trainerID string, change func(tx pgx.Tx) error) error {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockTrainer(ctx, tx, trainerID); err != nil {
		return err
	}
	if err := change(tx); err != nil {
		return hourConflict(err)
	}
	return tx.Commit(ctx)
}

func lockTrainer(ctx context.Context, tx pgx.Tx, trainerID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, trainerID)
	return err
}

// hourTaken reports whether the trainer has a session or a waiting move then.
// except is a booking that does not count, or empty.
func hourTaken(ctx context.Context, tx pgx.Tx, trainerID, except string, start, end time.Time) (bool, error) {
	var taken bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM bookings WHERE trainer_user_id = $1 AND status IN ('requested', 'confirmed')
			  AND starts_at < $4 AND ends_at > $3 AND id::text <> $2
		) OR EXISTS (
			SELECT 1 FROM booking_moves WHERE trainer_user_id = $1 AND expires_at > now()
			  AND starts_at < $4 AND ends_at > $3 AND booking_id::text <> $2
		)`, trainerID, except, start, end).Scan(&taken)
	return taken, err
}

// insertBooking writes one hour with the trainer's rule of this moment. The
// caller holds the trainer.
func insertBooking(ctx context.Context, tx pgx.Tx, booking port.Booking) error {
	if schedule.HoldsSlot(schedule.Status(booking.Status)) {
		taken, err := hourTaken(ctx, tx, booking.TrainerUserID, "", booking.StartsAt, booking.EndsAt)
		if err != nil {
			return err
		}
		if taken {
			return schedule.ErrHourBooked
		}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO bookings (id, fitness_center_id, branch_id, trainer_user_id, client_user_id, series_id, starts_at, ends_at, status,
		                      cancel_cutoff_hours, late_cancel_counts, no_show_counts)
		SELECT $1, $2::uuid, $3, $4::uuid, $5, NULLIF($6, '')::uuid, $7, $8, $9,
		       COALESCE(p.cancel_cutoff_hours, $10), COALESCE(p.late_cancel_counts, $11), COALESCE(p.no_show_counts, $12)
		FROM (SELECT 1) one
		LEFT JOIN trainer_policies p ON p.fitness_center_id = $2::uuid AND p.trainer_user_id = $4::uuid`,
		booking.ID, booking.FitnessCenterID, booking.BranchID, booking.TrainerUserID, booking.ClientUserID,
		booking.SeriesID, booking.StartsAt, booking.EndsAt, booking.Status,
		schedule.DefaultPolicy.CutoffHours, schedule.DefaultPolicy.LateCancelCounts, schedule.DefaultPolicy.NoShowCounts)
	return err
}

// hourConflict is the exclusion constraint, which stays as the last guard.
func hourConflict(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23P01" {
		return schedule.ErrHourBooked
	}
	return err
}

func (s *Store) ListBookings(ctx context.Context, centerID, clientID, trainerID string, from, to time.Time) ([]port.Booking, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT `+bookingColumns+`
		WHERE b.fitness_center_id = $1
		  AND ($2 = '' OR b.client_user_id = $2::uuid)
		  AND ($3 = '' OR b.trainer_user_id = $3::uuid)
		  AND b.starts_at < $5 AND b.ends_at > $4
		ORDER BY b.starts_at`, centerID, clientID, trainerID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBookings(rows)
}

func (s *Store) ListCompleted(ctx context.Context, centerID, clientID, trainerID string, before time.Time, limit int) ([]port.Booking, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT `+bookingColumns+`
		WHERE b.fitness_center_id = $1
		  AND b.client_user_id = $2::uuid
		  AND ($3 = '' OR b.trainer_user_id = $3::uuid OR b.cover_for = $3::uuid)
		  AND b.status = 'completed' AND b.starts_at < $4
		ORDER BY b.starts_at DESC
		LIMIT $5`, centerID, clientID, trainerID, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBookings(rows)
}

// bookingColumns is every column scanBooking reads, and the tables they come from.
const bookingColumns = `b.id::text, b.fitness_center_id::text, b.branch_id::text,
		       b.trainer_user_id::text, b.client_user_id::text,
		       trainer.display_name, client.display_name, COALESCE(b.series_id::text, ''),
		       b.starts_at, b.ends_at, b.status,
		       EXISTS (SELECT 1 FROM session_logs l WHERE l.booking_id = b.id), b.counts_session, b.client_confirmed_at,
		       COALESCE(b.cancelled_by <> b.client_user_id, false),
		       b.cancel_cutoff_hours, b.late_cancel_counts, b.no_show_counts,
		       mv.starts_at, mv.ends_at, mv.expires_at, mv.created_at,
		       COALESCE(b.cover_for::text, ''), COALESCE(own.display_name, ''), b.cover_consent
		FROM bookings b
		JOIN users trainer ON trainer.id = b.trainer_user_id
		JOIN users client ON client.id = b.client_user_id
		LEFT JOIN users own ON own.id = b.cover_for
		LEFT JOIN booking_moves mv ON mv.booking_id = b.id AND mv.expires_at > now()`

func scanBooking(row pgx.Row) (port.Booking, error) {
	var booking port.Booking
	var coming, moveStart, moveEnd, moveExpires, moveAsked *time.Time
	err := row.Scan(&booking.ID, &booking.FitnessCenterID, &booking.BranchID, &booking.TrainerUserID, &booking.ClientUserID,
		&booking.TrainerName, &booking.ClientName, &booking.SeriesID, &booking.StartsAt, &booking.EndsAt, &booking.Status,
		&booking.HasLog, &booking.Counts, &coming, &booking.ByTrainer,
		&booking.Rule.CutoffHours, &booking.Rule.LateCancelCounts, &booking.Rule.NoShowCounts,
		&moveStart, &moveEnd, &moveExpires, &moveAsked, &booking.CoverFor, &booking.CoverForName, &booking.Consent)
	if err != nil {
		return port.Booking{}, err
	}
	if coming != nil {
		booking.ComingAt = *coming
	}
	if moveStart != nil {
		booking.Move = &port.PendingMove{StartsAt: *moveStart, EndsAt: *moveEnd, ExpiresAt: *moveExpires, AskedAt: *moveAsked}
	}
	return booking, nil
}

func scanBookings(rows pgx.Rows) ([]port.Booking, error) {
	out := []port.Booking{}
	for rows.Next() {
		booking, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, booking)
	}
	return out, rows.Err()
}

func (s *Store) FindBooking(ctx context.Context, centerID, bookingID string) (port.Booking, error) {
	booking, err := scanBooking(s.db(ctx).QueryRow(ctx, `
		SELECT `+bookingColumns+`
		WHERE b.fitness_center_id = $1 AND b.id = $2`, centerID, bookingID))
	if errors.Is(err, pgx.ErrNoRows) {
		return port.Booking{}, user.ErrNotFound
	}
	return booking, err
}

func (s *Store) ChangeStatus(ctx context.Context, centerID, bookingID string, from []schedule.Status, to schedule.Status) error {
	allowed := make([]string, 0, len(from))
	for _, status := range from {
		allowed = append(allowed, string(status))
	}
	tag, err := s.db(ctx).Exec(ctx, `
		UPDATE bookings SET status = $4, updated_at = now(),
		       counts_session = CASE WHEN $4 = 'declined' THEN false ELSE counts_session END
		WHERE fitness_center_id = $1 AND id = $2 AND status = ANY($3)`, centerID, bookingID, allowed, string(to))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return s.missingOrChanged(ctx, centerID, bookingID)
	}
	return nil
}

// missingOrChanged explains an update that touched no row.
func (s *Store) missingOrChanged(ctx context.Context, centerID, bookingID string) error {
	var found bool
	err := s.db(ctx).QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM bookings WHERE fitness_center_id = $1 AND id = $2)`, centerID, bookingID).Scan(&found)
	if err != nil {
		return err
	}
	if !found {
		return user.ErrNotFound
	}
	return schedule.ErrStatusChanged
}

func (s *Store) ChangeSeriesStatus(ctx context.Context, centerID, seriesID string, from, to schedule.Status) (int, error) {
	tag, err := s.db(ctx).Exec(ctx, `
		UPDATE bookings SET status = $4, updated_at = now(),
		       counts_session = CASE WHEN $4 = 'declined' THEN false ELSE counts_session END
		WHERE fitness_center_id = $1 AND series_id = $2 AND status = $3`, centerID, seriesID, string(from), string(to))
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) SaveSeries(ctx context.Context, series port.Series, bookings []port.Booking) ([]string, error) {
	clashed := []string{}
	err := s.withTrainer(ctx, series.TrainerUserID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO booking_series (id, fitness_center_id, branch_id, trainer_user_id, client_user_id, weekday, local_start, local_end, starts_on)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			series.ID, series.FitnessCenterID, series.BranchID, series.TrainerUserID, series.ClientUserID,
			series.Weekday, series.LocalStart, series.LocalEnd, series.StartsOn)
		if err != nil {
			return err
		}
		for _, booking := range bookings {
			err := insertBooking(ctx, tx, booking)
			if errors.Is(err, schedule.ErrHourBooked) {
				clashed = append(clashed, booking.ID)
				continue
			}
			if err != nil {
				return err
			}
		}
		if len(clashed) == len(bookings) {
			return schedule.ErrNoFreeDates
		}
		return nil
	})
	return clashed, err
}

func (s *Store) SeriesBookings(ctx context.Context, centerID, seriesID string) ([]port.Booking, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT `+bookingColumns+`
		WHERE b.fitness_center_id = $1 AND b.series_id = $2
		ORDER BY b.starts_at`, centerID, seriesID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBookings(rows)
}

func (s *Store) SetComing(ctx context.Context, centerID, bookingID string, at time.Time) error {
	tag, err := s.db(ctx).Exec(ctx, `
		UPDATE bookings SET client_confirmed_at = COALESCE(client_confirmed_at, $3), updated_at = now()
		WHERE fitness_center_id = $1 AND id = $2 AND status = 'confirmed'`, centerID, bookingID, at)
	if err == nil && tag.RowsAffected() == 0 {
		return s.missingOrChanged(ctx, centerID, bookingID)
	}
	return err
}

func (s *Store) MoveBooking(ctx context.Context, centerID, bookingID string, start, end time.Time) error {
	return s.changeHour(ctx, centerID, bookingID, func(tx pgx.Tx, trainerID, status string) error {
		if status != string(schedule.StatusRequested) {
			return schedule.ErrStatusChanged
		}
		if err := free(ctx, tx, trainerID, bookingID, start, end); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE bookings SET starts_at = $2, ends_at = $3, updated_at = now() WHERE id = $1`, bookingID, start, end)
		return err
	})
}

func (s *Store) AskMove(ctx context.Context, centerID, bookingID string, start, end, expires time.Time) error {
	return s.changeHour(ctx, centerID, bookingID, func(tx pgx.Tx, trainerID, status string) error {
		if status != string(schedule.StatusConfirmed) {
			return schedule.ErrStatusChanged
		}
		if err := free(ctx, tx, trainerID, bookingID, start, end); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO booking_moves (booking_id, trainer_user_id, starts_at, ends_at, expires_at) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (booking_id) DO UPDATE
			SET trainer_user_id = EXCLUDED.trainer_user_id, starts_at = EXCLUDED.starts_at, ends_at = EXCLUDED.ends_at,
			    expires_at = EXCLUDED.expires_at, created_at = now()
			WHERE booking_moves.expires_at <= now()`, bookingID, trainerID, start, end, expires)
		if err == nil && tag.RowsAffected() == 0 {
			return schedule.ErrMoveWaiting
		}
		return err
	})
}

func (s *Store) ConfirmMove(ctx context.Context, centerID, bookingID string) error {
	return s.changeHour(ctx, centerID, bookingID, func(tx pgx.Tx, _, status string) error {
		if status != string(schedule.StatusConfirmed) {
			return schedule.ErrMoveClosed
		}
		var start, end time.Time
		err := tx.QueryRow(ctx, `
			DELETE FROM booking_moves WHERE booking_id = $1 AND expires_at > now() RETURNING starts_at, ends_at`, bookingID).Scan(&start, &end)
		if errors.Is(err, pgx.ErrNoRows) {
			return schedule.ErrMoveClosed
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE bookings SET starts_at = $2, ends_at = $3, client_confirmed_at = NULL, updated_at = now() WHERE id = $1`, bookingID, start, end)
		return err
	})
}

func (s *Store) DropMove(ctx context.Context, centerID, bookingID string) error {
	return s.changeHour(ctx, centerID, bookingID, func(tx pgx.Tx, _, _ string) error {
		tag, err := tx.Exec(ctx, `DELETE FROM booking_moves WHERE booking_id = $1 AND expires_at > now()`, bookingID)
		if err == nil && tag.RowsAffected() == 0 {
			return schedule.ErrMoveClosed
		}
		return err
	})
}

// changeHour locks the trainer and then the booking, always in that order.
func (s *Store) changeHour(ctx context.Context, centerID, bookingID string, change func(tx pgx.Tx, trainerID, status string) error) error {
	var trainerID string
	err := s.db(ctx).QueryRow(ctx, `
		SELECT trainer_user_id::text FROM bookings WHERE fitness_center_id = $1 AND id = $2`, centerID, bookingID).Scan(&trainerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return user.ErrNotFound
	}
	if err != nil {
		return err
	}
	return s.withTrainer(ctx, trainerID, func(tx pgx.Tx) error {
		var status, current string
		err := tx.QueryRow(ctx, `SELECT status, trainer_user_id::text FROM bookings WHERE id = $1 FOR UPDATE`, bookingID).Scan(&status, &current)
		if err != nil {
			return err
		}
		if current != trainerID {
			return schedule.ErrStatusChanged
		}
		return change(tx, trainerID, status)
	})
}

func free(ctx context.Context, tx pgx.Tx, trainerID, except string, start, end time.Time) error {
	taken, err := hourTaken(ctx, tx, trainerID, except, start, end)
	if err == nil && taken {
		return schedule.ErrHourBooked
	}
	return err
}

func (s *Store) GiveTo(ctx context.Context, centerID, bookingID, trainerID, coverFor string) error {
	return s.withTrainer(ctx, trainerID, func(tx pgx.Tx) error {
		var start, end time.Time
		var status string
		err := tx.QueryRow(ctx, `
			SELECT starts_at, ends_at, status FROM bookings WHERE fitness_center_id = $1 AND id = $2 FOR UPDATE`,
			centerID, bookingID).Scan(&start, &end, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return user.ErrNotFound
		}
		if err != nil {
			return err
		}
		if !schedule.HoldsSlot(schedule.Status(status)) {
			return schedule.ErrStatusChanged
		}
		if err := free(ctx, tx, trainerID, bookingID, start, end); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM booking_moves WHERE booking_id = $1 AND trainer_user_id <> $2`, bookingID, trainerID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE bookings SET trainer_user_id = $2, cover_for = NULLIF($3, '')::uuid, updated_at = now(),
			       cover_consent = CASE WHEN trainer_user_id = $2 THEN cover_consent END,
			       client_confirmed_at = CASE WHEN trainer_user_id = $2 THEN client_confirmed_at END
			WHERE id = $1`, bookingID, trainerID, coverFor)
		return err
	})
}

func (s *Store) SetConsent(ctx context.Context, centerID, bookingID string, share bool) error {
	tag, err := s.db(ctx).Exec(ctx, `
		UPDATE bookings SET cover_consent = $3, updated_at = now()
		WHERE fitness_center_id = $1 AND id = $2 AND status = 'confirmed' AND cover_for IS NOT NULL`, centerID, bookingID, share)
	if err == nil && tag.RowsAffected() == 0 {
		return s.missingOrChanged(ctx, centerID, bookingID)
	}
	return err
}

func (s *Store) OpenOf(ctx context.Context, centerID, trainerID string, after time.Time) ([]port.Booking, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT `+bookingColumns+`
		WHERE b.fitness_center_id = $1 AND (b.trainer_user_id = $2 OR b.cover_for = $2)
		  AND b.status IN ('requested', 'confirmed') AND b.ends_at > $3
		ORDER BY b.starts_at`, centerID, trainerID, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBookings(rows)
}

func (s *Store) ClearHours(ctx context.Context, centerID, trainerID string) error {
	for _, sql := range []string{
		`DELETE FROM availability_rules WHERE fitness_center_id = $1 AND trainer_user_id = $2`,
		`DELETE FROM availability_exceptions WHERE fitness_center_id = $1 AND trainer_user_id = $2`,
		`UPDATE client_invites SET revoked_at = now()
		 WHERE fitness_center_id = $1 AND trainer_user_id = $2 AND accepted_at IS NULL AND revoked_at IS NULL`,
	} {
		if _, err := s.db(ctx).Exec(ctx, sql, centerID, trainerID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GiveSeries(ctx context.Context, centerID, clientID, fromTrainerID, toTrainerID string) error {
	_, err := s.db(ctx).Exec(ctx, `
		UPDATE booking_series SET trainer_user_id = $4, updated_at = now()
		WHERE fitness_center_id = $1 AND client_user_id = $2 AND trainer_user_id = $3`, centerID, clientID, fromTrainerID, toTrainerID)
	return err
}

func (s *Store) AddAudit(ctx context.Context, centerID string, event port.AuditEvent) error {
	_, err := s.db(ctx).Exec(ctx, `
		INSERT INTO audit_events (id, fitness_center_id, actor_user_id, action, entity_type, entity_id)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, $5)`, centerID, event.ActorID, event.Action, event.EntityType, event.EntityID)
	return err
}

func (s *Store) SaveSeriesSkip(ctx context.Context, centerID, branchID, seriesID, occurrence string) error {
	_, err := s.db(ctx).Exec(ctx, `
		INSERT INTO booking_series_exceptions (id, series_id, fitness_center_id, branch_id, occurrence_on, kind)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, 'skip')`, seriesID, centerID, branchID, occurrence)
	return err
}

func (s *Store) AddNotification(ctx context.Context, notice port.Notification) error {
	_, err := s.db(ctx).Exec(ctx, `
		INSERT INTO notifications (id, fitness_center_id, user_id, kind, booking_id, client_user_id)
		VALUES ($1, $2, $3, $4, NULLIF($5, '')::uuid, NULLIF($6, '')::uuid)`,
		notice.ID, notice.FitnessCenterID, notice.UserID, notice.Kind, notice.BookingID, notice.ClientUserID)
	return err
}

func (s *Store) ListNotifications(ctx context.Context, centerID, userID string) ([]port.Notification, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT id::text, fitness_center_id::text, user_id::text, kind, COALESCE(booking_id::text, ''), COALESCE(client_user_id::text, ''), read_at, created_at
		FROM notifications
		WHERE fitness_center_id = $1 AND user_id = $2
		ORDER BY created_at DESC`, centerID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.Notification{}
	for rows.Next() {
		var notice port.Notification
		var readAt *time.Time
		if err := rows.Scan(&notice.ID, &notice.FitnessCenterID, &notice.UserID, &notice.Kind, &notice.BookingID, &notice.ClientUserID, &readAt, &notice.CreatedAt); err != nil {
			return nil, err
		}
		notice.Read = readAt != nil
		out = append(out, notice)
	}
	return out, rows.Err()
}

func (s *Store) ReadNotification(ctx context.Context, centerID, userID, noticeID string) (port.Notification, error) {
	var notice port.Notification
	err := s.db(ctx).QueryRow(ctx, `
		UPDATE notifications SET read_at = now()
		WHERE id = $1 AND fitness_center_id = $2 AND user_id = $3
		RETURNING id::text, fitness_center_id::text, user_id::text, kind, COALESCE(booking_id::text, ''), COALESCE(client_user_id::text, ''), created_at`,
		noticeID, centerID, userID).Scan(&notice.ID, &notice.FitnessCenterID, &notice.UserID, &notice.Kind, &notice.BookingID, &notice.ClientUserID, &notice.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return port.Notification{}, user.ErrNotFound
	}
	if err != nil {
		return port.Notification{}, err
	}
	notice.Read = true
	return notice, nil
}

func (s *Store) SaveLog(ctx context.Context, log port.SessionLog, seen time.Time) error {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The booking row is the lock. Two saves for one session run one by one.
	var branchID, trainerID, status string
	err = tx.QueryRow(ctx, `
		SELECT branch_id::text, trainer_user_id::text, status FROM bookings
		WHERE id = $1 AND fitness_center_id = $2
		FOR UPDATE`, log.BookingID, log.FitnessCenterID).Scan(&branchID, &trainerID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return user.ErrNotFound
	}
	if err != nil {
		return err
	}
	var stored time.Time
	hasLog := true
	err = tx.QueryRow(ctx, `SELECT updated_at FROM session_logs WHERE booking_id = $1`, log.BookingID).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		hasLog = false
	} else if err != nil {
		return err
	}
	if err := schedule.CanWriteLog(schedule.Status(status), hasLog); err != nil {
		return err
	}
	if err := schedule.CheckLogVersion(hasLog, stored, seen); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO session_logs (id, booking_id, fitness_center_id, branch_id, note)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (booking_id) DO UPDATE SET note = EXCLUDED.note, updated_at = now()`,
		log.ID, log.BookingID, log.FitnessCenterID, branchID, log.Note)
	if err != nil {
		return err
	}
	var logID string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM session_logs WHERE booking_id = $1`, log.BookingID).Scan(&logID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM session_log_sets WHERE session_log_id = $1`, logID); err != nil {
		return err
	}
	for i, set := range log.Sets {
		if _, err := tx.Exec(ctx, `
			INSERT INTO session_log_sets (id, session_log_id, fitness_center_id, branch_id, position, exercise_name, exercise_key, reps, load, load_kg, unit)
			VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, $6, $7, $8::text, $8::text::numeric, 'kg')`,
			logID, log.FitnessCenterID, branchID, i, set.ExerciseName, training.Key(set.ExerciseName), set.Reps, set.Load); err != nil {
			return err
		}
	}
	if !hasLog {
		if err := finish(ctx, tx, log.BookingID, trainerID, schedule.Outcome{Status: schedule.StatusCompleted, Counts: true}); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (id, fitness_center_id, actor_user_id, action, entity_type, entity_id)
		VALUES (gen_random_uuid(), $1, $2, 'session_log', 'session_log', $3)`,
		log.FitnessCenterID, trainerID, logID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) FindLog(ctx context.Context, centerID, bookingID string) (port.SessionLog, error) {
	var log port.SessionLog
	err := s.db(ctx).QueryRow(ctx, `
		SELECT id::text, booking_id::text, fitness_center_id::text, branch_id::text, note, updated_at
		FROM session_logs WHERE fitness_center_id = $1 AND booking_id = $2`, centerID, bookingID).Scan(
		&log.ID, &log.BookingID, &log.FitnessCenterID, &log.BranchID, &log.Note, &log.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return port.SessionLog{}, user.ErrNotFound
	}
	if err != nil {
		return port.SessionLog{}, err
	}
	rows, err := s.db(ctx).Query(ctx, `
		SELECT exercise_name, reps, load, unit FROM session_log_sets
		WHERE session_log_id = $1 ORDER BY position`, log.ID)
	if err != nil {
		return port.SessionLog{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var set port.SessionSet
		if err := rows.Scan(&set.ExerciseName, &set.Reps, &set.Load, &set.Unit); err != nil {
			return port.SessionLog{}, err
		}
		log.Sets = append(log.Sets, set)
	}
	return log, rows.Err()
}

func (s *Store) AssignedClients(ctx context.Context, centerID, trainerID string) ([]port.AssignedClient, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT a.client_user_id::text, users.display_name
		FROM trainer_assignments a JOIN users ON users.id = a.client_user_id
		WHERE a.fitness_center_id = $1 AND a.trainer_user_id = $2
		ORDER BY lower(users.display_name), a.client_user_id`, centerID, trainerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.AssignedClient{}
	for rows.Next() {
		var client port.AssignedClient
		if err := rows.Scan(&client.UserID, &client.DisplayName); err != nil {
			return nil, err
		}
		out = append(out, client)
	}
	return out, rows.Err()
}

func (s *Store) ListAudits(ctx context.Context, centerID string) ([]port.AuditEvent, error) {
	rows, err := s.db(ctx).Query(ctx, `
		SELECT actor_user_id::text, action, entity_type, entity_id::text
		FROM audit_events WHERE fitness_center_id = $1 ORDER BY created_at`, centerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []port.AuditEvent{}
	for rows.Next() {
		var event port.AuditEvent
		if err := rows.Scan(&event.ActorID, &event.Action, &event.EntityType, &event.EntityID); err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	return out, rows.Err()
}
