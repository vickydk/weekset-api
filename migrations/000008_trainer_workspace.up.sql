-- A solo_trainer center is one trainer without a club. The owner invites clients.
ALTER TABLE fitness_centers ADD COLUMN kind text NOT NULL DEFAULT 'center' CHECK (kind IN ('center', 'solo_trainer'));
ALTER TABLE fitness_centers ADD COLUMN owner_user_id uuid REFERENCES users (id);
ALTER TABLE fitness_centers ADD CHECK (kind <> 'solo_trainer' OR owner_user_id IS NOT NULL);

-- token_hash only. The link is shown once.
CREATE TABLE client_invites (
    id uuid PRIMARY KEY,
    fitness_center_id uuid NOT NULL REFERENCES fitness_centers (id),
    branch_id uuid NOT NULL,
    trainer_user_id uuid NOT NULL REFERENCES users (id),
    client_name text NOT NULL,
    token_hash text NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    accepted_at timestamptz,
    accepted_user_id uuid REFERENCES users (id),
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (branch_id, fitness_center_id) REFERENCES branches (id, fitness_center_id)
);

CREATE INDEX client_invites_trainer_idx ON client_invites (fitness_center_id, trainer_user_id);
