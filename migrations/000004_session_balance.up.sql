-- The balance is the sum of delta for one client at one center. Rows are only
-- added. A mistake gets a correction row.
CREATE TABLE session_ledger (
    id uuid PRIMARY KEY,
    fitness_center_id uuid NOT NULL REFERENCES fitness_centers (id),
    client_user_id uuid NOT NULL REFERENCES users (id),
    trainer_user_id uuid NOT NULL REFERENCES users (id),
    actor_user_id uuid NOT NULL REFERENCES users (id),
    booking_id uuid REFERENCES bookings (id),
    delta integer NOT NULL,
    reason text NOT NULL CHECK (reason IN (
        'opening', 'added', 'completed', 'no_show', 'late_cancelled', 'waived', 'correction'
    )),
    note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    seq bigint GENERATED ALWAYS AS IDENTITY,
    CHECK (reason <> 'correction' OR (note <> '' AND delta <> 0)),
    CHECK ((reason IN ('completed', 'no_show', 'late_cancelled', 'waived')) = (booking_id IS NOT NULL))
);

CREATE INDEX session_ledger_client_idx ON session_ledger (fitness_center_id, client_user_id, seq);
CREATE UNIQUE INDEX session_ledger_one_opening_idx ON session_ledger (fitness_center_id, client_user_id)
    WHERE reason = 'opening';
CREATE UNIQUE INDEX session_ledger_one_use_idx ON session_ledger (booking_id)
    WHERE reason IN ('completed', 'no_show', 'late_cancelled');
CREATE UNIQUE INDEX session_ledger_one_waive_idx ON session_ledger (booking_id)
    WHERE reason = 'waived';

CREATE TABLE client_balances (
    fitness_center_id uuid NOT NULL REFERENCES fitness_centers (id),
    client_user_id uuid NOT NULL REFERENCES users (id),
    valid_until date,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (fitness_center_id, client_user_id)
);

-- A reported balance row is about a client, not a session.
ALTER TABLE notifications ADD COLUMN client_user_id uuid REFERENCES users (id);
