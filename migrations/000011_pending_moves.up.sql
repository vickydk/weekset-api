-- The trainer's rule of the moment a session was booked. A new rule applies to
-- sessions booked after it.
ALTER TABLE bookings ADD COLUMN cancel_cutoff_hours smallint NOT NULL DEFAULT 12 CHECK (cancel_cutoff_hours BETWEEN 0 AND 168);
ALTER TABLE bookings ADD COLUMN late_cancel_counts boolean NOT NULL DEFAULT true;
ALTER TABLE bookings ADD COLUMN no_show_counts boolean NOT NULL DEFAULT true;

UPDATE bookings b SET cancel_cutoff_hours = p.cancel_cutoff_hours,
    late_cancel_counts = p.late_cancel_counts, no_show_counts = p.no_show_counts
FROM trainer_policies p
WHERE p.fitness_center_id = b.fitness_center_id AND p.trainer_user_id = b.trainer_user_id;

-- The new hour a client asked for. The old hour stays on the booking until the
-- trainer answers. A row past expires_at holds nothing.
CREATE TABLE booking_moves (
    booking_id uuid PRIMARY KEY REFERENCES bookings (id) ON DELETE CASCADE,
    trainer_user_id uuid NOT NULL REFERENCES users (id),
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (ends_at > starts_at)
);

CREATE INDEX booking_moves_trainer_idx ON booking_moves (trainer_user_id, starts_at);
