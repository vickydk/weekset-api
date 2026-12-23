ALTER TABLE bookings DROP CONSTRAINT bookings_status_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_status_check CHECK (status IN (
    'requested', 'confirmed', 'declined', 'cancelled', 'completed', 'late_cancelled', 'no_show'
));

-- counts_session is null while the session is open. It is stored with the
-- outcome, so a later change of the trainer's rule does not rewrite it.
ALTER TABLE bookings ADD COLUMN counts_session boolean;
ALTER TABLE bookings ADD COLUMN cancelled_by uuid REFERENCES users (id);
ALTER TABLE bookings ADD COLUMN outcome_at timestamptz;

UPDATE bookings SET counts_session = (status = 'completed'), outcome_at = updated_at
WHERE status IN ('declined', 'cancelled', 'completed');

CREATE TABLE trainer_policies (
    fitness_center_id uuid NOT NULL REFERENCES fitness_centers (id),
    trainer_user_id uuid NOT NULL REFERENCES users (id),
    cancel_cutoff_hours smallint NOT NULL CHECK (cancel_cutoff_hours BETWEEN 0 AND 168),
    late_cancel_counts boolean NOT NULL,
    no_show_counts boolean NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (fitness_center_id, trainer_user_id)
);
