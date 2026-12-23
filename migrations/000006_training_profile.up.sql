-- limits can be health information. Only the client and the assigned trainer read it.
CREATE TABLE training_profiles (
    fitness_center_id uuid NOT NULL REFERENCES fitness_centers (id),
    client_user_id uuid NOT NULL REFERENCES users (id),
    goal text NOT NULL DEFAULT '' CHECK (char_length(goal) <= 200),
    limits text NOT NULL DEFAULT '' CHECK (char_length(limits) <= 500),
    checked_on date NOT NULL,
    updated_by uuid NOT NULL REFERENCES users (id),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (fitness_center_id, client_user_id)
);
