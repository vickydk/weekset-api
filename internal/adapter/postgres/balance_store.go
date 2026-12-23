package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vickydk/weekset-api/internal/domain/balance"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Store) SaveOutcome(ctx context.Context, centerID, bookingID, actorID string, from schedule.Status, outcome schedule.Outcome) error {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `
		SELECT status FROM bookings WHERE fitness_center_id = $1 AND id = $2 FOR UPDATE`, centerID, bookingID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return user.ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != string(from) {
		return schedule.ErrStatusChanged
	}
	if err := finish(ctx, tx, bookingID, actorID, outcome); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// finish ends one session and uses one from a started balance. The caller
// holds the booking row, and the unique index allows one use per booking.
func finish(ctx context.Context, tx pgx.Tx, bookingID, actorID string, outcome schedule.Outcome) error {
	_, err := tx.Exec(ctx, `
		UPDATE bookings SET status = $2, counts_session = $3, outcome_at = now(), updated_at = now(),
		       cancelled_by = CASE WHEN $2 IN ('cancelled', 'late_cancelled') THEN $4::uuid END
		WHERE id = $1`, bookingID, string(outcome.Status), outcome.Counts, actorID)
	if err != nil {
		return err
	}
	// The end of the session frees the hour a waiting move held.
	if _, err := tx.Exec(ctx, `DELETE FROM booking_moves WHERE booking_id = $1`, bookingID); err != nil || !outcome.Counts {
		return err
	}
	var centerID, clientID, trainerID string
	err = tx.QueryRow(ctx, `
		SELECT fitness_center_id::text, client_user_id::text, trainer_user_id::text FROM bookings WHERE id = $1`,
		bookingID).Scan(&centerID, &clientID, &trainerID)
	if err != nil {
		return err
	}
	before, err := lockBalance(ctx, tx, centerID, clientID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO session_ledger (id, fitness_center_id, client_user_id, trainer_user_id, actor_user_id, booking_id, delta, reason)
		SELECT gen_random_uuid(), b.fitness_center_id, b.client_user_id, b.trainer_user_id, $2, b.id, -1, $3
		FROM bookings b
		WHERE b.id = $1 AND EXISTS (
			SELECT 1 FROM session_ledger l
			WHERE l.fitness_center_id = b.fitness_center_id AND l.client_user_id = b.client_user_id)`,
		bookingID, actorID, string(outcome.Status))
	if err != nil {
		return err
	}
	return noticeLow(ctx, tx, centerID, clientID, trainerID, before)
}

// lockBalance makes the changes of one client's balance run one by one, and
// returns the sessions left before this change.
func lockBalance(ctx context.Context, tx pgx.Tx, centerID, clientID string) (int, error) {
	_, err := tx.Exec(ctx, `
		INSERT INTO client_balances (fitness_center_id, client_user_id) VALUES ($1, $2)
		ON CONFLICT (fitness_center_id, client_user_id) DO UPDATE SET updated_at = now()`, centerID, clientID)
	if err != nil {
		return 0, err
	}
	return left(ctx, tx, centerID, clientID)
}

func left(ctx context.Context, tx pgx.Tx, centerID, clientID string) (int, error) {
	var sum int
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(sum(delta), 0)::int FROM session_ledger
		WHERE fitness_center_id = $1 AND client_user_id = $2`, centerID, clientID).Scan(&sum)
	return sum, err
}

// noticeLow tells the client and the trainer once for each top-up. The caller
// holds the balance.
func noticeLow(ctx context.Context, tx pgx.Tx, centerID, clientID, trainerID string, before int) error {
	after, err := left(ctx, tx, centerID, clientID)
	if err != nil || !balance.TurnsLow(before, after) {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE client_balances b SET low_noticed_seq = top.seq
		FROM (SELECT max(seq) AS seq FROM session_ledger
		      WHERE fitness_center_id = $1 AND client_user_id = $2 AND reason IN ('opening', 'added')) top
		WHERE b.fitness_center_id = $1 AND b.client_user_id = $2 AND b.low_noticed_seq IS DISTINCT FROM top.seq`, centerID, clientID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO notifications (id, fitness_center_id, user_id, kind, client_user_id)
		SELECT gen_random_uuid(), $1, person, $4, $2
		FROM unnest(ARRAY[$2::uuid, $3::uuid]) person`, centerID, clientID, trainerID, balance.NoticeLow)
	return err
}

func (s *Store) NoticeValidUntil(ctx context.Context, now time.Time) error {
	_, err := s.db(ctx).Exec(ctx, `
		WITH due AS (
			UPDATE client_balances b SET until_noticed = b.valid_until
			FROM fitness_centers c
			WHERE c.id = b.fitness_center_id
			  AND b.until_noticed IS DISTINCT FROM b.valid_until
			  AND b.valid_until - ($1::timestamptz AT TIME ZONE c.timezone)::date BETWEEN 0 AND $2::int
			  AND EXISTS (SELECT 1 FROM session_ledger l
			              WHERE l.fitness_center_id = b.fitness_center_id AND l.client_user_id = b.client_user_id)
			RETURNING b.fitness_center_id, b.client_user_id
		)
		INSERT INTO notifications (id, fitness_center_id, user_id, kind, client_user_id)
		SELECT gen_random_uuid(), due.fitness_center_id, due.client_user_id, $3::text, due.client_user_id FROM due
		UNION ALL
		SELECT gen_random_uuid(), due.fitness_center_id, a.trainer_user_id, $3::text, due.client_user_id
		FROM due JOIN trainer_assignments a
		  ON a.fitness_center_id = due.fitness_center_id AND a.client_user_id = due.client_user_id`,
		now, balance.UntilDays, balance.NoticeUntil)
	return err
}

func (s *Store) Waive(ctx context.Context, centerID, bookingID, actorID string) error {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE bookings SET counts_session = false, updated_at = now()
		WHERE fitness_center_id = $1 AND id = $2 AND counts_session
		  AND status IN ('late_cancelled', 'no_show')`, centerID, bookingID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return s.missingOrChanged(ctx, centerID, bookingID)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO session_ledger (id, fitness_center_id, client_user_id, trainer_user_id, actor_user_id, booking_id, delta, reason)
		SELECT gen_random_uuid(), fitness_center_id, client_user_id, trainer_user_id, $2, booking_id, 1, 'waived'
		FROM session_ledger
		WHERE booking_id = $1 AND reason IN ('late_cancelled', 'no_show')`, bookingID, actorID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) FindPolicy(ctx context.Context, centerID, trainerID string) (schedule.Policy, error) {
	var policy schedule.Policy
	err := s.db(ctx).QueryRow(ctx, `
		SELECT cancel_cutoff_hours, late_cancel_counts, no_show_counts FROM trainer_policies
		WHERE fitness_center_id = $1 AND trainer_user_id = $2`, centerID, trainerID).Scan(
		&policy.CutoffHours, &policy.LateCancelCounts, &policy.NoShowCounts)
	if errors.Is(err, pgx.ErrNoRows) {
		return schedule.Policy{}, user.ErrNotFound
	}
	return policy, err
}

func (s *Store) SavePolicy(ctx context.Context, centerID, trainerID string, policy schedule.Policy) error {
	_, err := s.db(ctx).Exec(ctx, `
		INSERT INTO trainer_policies (fitness_center_id, trainer_user_id, cancel_cutoff_hours, late_cancel_counts, no_show_counts)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (fitness_center_id, trainer_user_id) DO UPDATE
		SET cancel_cutoff_hours = EXCLUDED.cancel_cutoff_hours, late_cancel_counts = EXCLUDED.late_cancel_counts,
		    no_show_counts = EXCLUDED.no_show_counts, updated_at = now()`,
		centerID, trainerID, policy.CutoffHours, policy.LateCancelCounts, policy.NoShowCounts)
	return err
}

const ledgerColumns = `
	l.id::text, l.fitness_center_id::text, l.client_user_id::text, l.trainer_user_id::text, l.actor_user_id::text,
	actor.display_name, COALESCE(l.booking_id::text, ''), b.starts_at, l.delta, l.reason, l.note, l.client_note, l.created_at`

func scanEntry(row pgx.Row, more ...any) (port.LedgerEntry, error) {
	var entry port.LedgerEntry
	var sessionAt *time.Time
	dest := append([]any{
		&entry.ID, &entry.FitnessCenterID, &entry.ClientUserID, &entry.TrainerUserID, &entry.ActorUserID,
		&entry.ActorName, &entry.BookingID, &sessionAt, &entry.Delta, &entry.Reason, &entry.Note, &entry.ClientNote, &entry.CreatedAt,
	}, more...)
	err := row.Scan(dest...)
	if sessionAt != nil {
		entry.SessionAt = *sessionAt
	}
	return entry, err
}

func (s *Store) FindBalance(ctx context.Context, centerID, clientID string, limit int) (port.Balance, error) {
	out := port.Balance{Entries: []port.LedgerEntry{}}
	err := s.db(ctx).QueryRow(ctx, `
		SELECT COALESCE(to_char(valid_until, 'YYYY-MM-DD'), '') FROM client_balances
		WHERE fitness_center_id = $1 AND client_user_id = $2`, centerID, clientID).Scan(&out.ValidUntil)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return port.Balance{}, err
	}
	rows, err := s.db(ctx).Query(ctx, `
		SELECT `+ledgerColumns+`, (sum(l.delta) OVER (ORDER BY l.seq))::int
		FROM session_ledger l
		JOIN users actor ON actor.id = l.actor_user_id
		LEFT JOIN bookings b ON b.id = l.booking_id
		WHERE l.fitness_center_id = $1 AND l.client_user_id = $2
		ORDER BY l.seq DESC LIMIT $3`, centerID, clientID, limit)
	if err != nil {
		return port.Balance{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var left int
		entry, err := scanEntry(rows, &left)
		if err != nil {
			return port.Balance{}, err
		}
		entry.Left = left
		out.Entries = append(out.Entries, entry)
	}
	if len(out.Entries) > 0 {
		out.Started = true
		out.Left = out.Entries[0].Left
	}
	return out, rows.Err()
}

func (s *Store) AddEntry(ctx context.Context, entry port.LedgerEntry) error {
	tx, err := s.db(ctx).Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	before, err := lockBalance(ctx, tx, entry.FitnessCenterID, entry.ClientUserID)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO session_ledger (id, fitness_center_id, client_user_id, trainer_user_id, actor_user_id, delta, reason, note)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8
		WHERE $7 = 'opening' OR EXISTS (
			SELECT 1 FROM session_ledger WHERE fitness_center_id = $2 AND client_user_id = $3)`,
		entry.ID, entry.FitnessCenterID, entry.ClientUserID, entry.TrainerUserID, entry.ActorUserID,
		entry.Delta, entry.Reason, entry.Note)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "session_ledger_one_opening_idx" {
		return balance.ErrStarted
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return balance.ErrNotStarted
	}
	if err := noticeLow(ctx, tx, entry.FitnessCenterID, entry.ClientUserID, entry.TrainerUserID, before); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) NoteEntry(ctx context.Context, centerID, entryID, note string) error {
	_, err := s.db(ctx).Exec(ctx, `
		UPDATE session_ledger SET client_note = $3 WHERE fitness_center_id = $1 AND id = $2`, centerID, entryID, note)
	return err
}

func (s *Store) FindEntry(ctx context.Context, centerID, entryID string) (port.LedgerEntry, error) {
	entry, err := scanEntry(s.db(ctx).QueryRow(ctx, `
		SELECT `+ledgerColumns+`
		FROM session_ledger l
		JOIN users actor ON actor.id = l.actor_user_id
		LEFT JOIN bookings b ON b.id = l.booking_id
		WHERE l.fitness_center_id = $1 AND l.id = $2`, centerID, entryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return port.LedgerEntry{}, user.ErrNotFound
	}
	return entry, err
}

func (s *Store) SetValidUntil(ctx context.Context, centerID, clientID, date string) error {
	_, err := s.db(ctx).Exec(ctx, `
		INSERT INTO client_balances (fitness_center_id, client_user_id, valid_until)
		VALUES ($1, $2, NULLIF($3, '')::date)
		ON CONFLICT (fitness_center_id, client_user_id) DO UPDATE
		SET valid_until = EXCLUDED.valid_until, updated_at = now()`, centerID, clientID, date)
	return err
}
