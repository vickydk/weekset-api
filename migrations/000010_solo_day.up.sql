-- An exercise comes from the library or is a typed name, never both.
ALTER TABLE solo_plan_items ALTER COLUMN exercise_id DROP NOT NULL;
ALTER TABLE solo_plan_items ADD COLUMN custom_name text;
ALTER TABLE solo_plan_items ADD CONSTRAINT solo_plan_items_one_exercise CHECK (
    (exercise_id IS NULL) <> (custom_name IS NULL) AND custom_name IS DISTINCT FROM ''
);

-- What the client did. The names are copies, so a changed plan keeps the result.
CREATE TABLE solo_logs (
    id uuid PRIMARY KEY,
    solo_plan_id uuid NOT NULL UNIQUE REFERENCES solo_plans (id),
    fitness_center_id uuid NOT NULL REFERENCES fitness_centers (id),
    client_user_id uuid NOT NULL REFERENCES users (id),
    note text NOT NULL DEFAULT '',
    finished_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX solo_logs_client_idx ON solo_logs (fitness_center_id, client_user_id);

CREATE TABLE solo_log_sets (
    solo_log_id uuid NOT NULL REFERENCES solo_logs (id) ON DELETE CASCADE,
    position integer NOT NULL CHECK (position >= 0),
    exercise_name text NOT NULL,
    exercise_key text NOT NULL,
    reps integer NOT NULL CHECK (reps > 0),
    load_kg numeric(5, 2),
    done boolean NOT NULL,
    PRIMARY KEY (solo_log_id, position)
);
