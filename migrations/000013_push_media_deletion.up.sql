-- The session of a notice gets its own column. It was the text after the colon.
ALTER TABLE notifications ADD COLUMN booking_id uuid REFERENCES bookings (id);
UPDATE notifications SET
    booking_id = (SELECT b.id FROM bookings b WHERE b.id::text = split_part(kind, ':', 2)),
    kind = split_part(kind, ':', 1);

-- One phone. A token belongs to who signed in on it last.
CREATE TABLE device_tokens (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id),
    token text NOT NULL UNIQUE,
    platform text NOT NULL CHECK (platform IN ('ios', 'android')),
    language text NOT NULL CHECK (language IN ('en', 'id')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX device_tokens_user_idx ON device_tokens (user_id);

CREATE TABLE notification_settings (
    user_id uuid PRIMARY KEY REFERENCES users (id),
    requests boolean NOT NULL,
    changes boolean NOT NULL,
    reminders boolean NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- The queue. A row is one alert for one phone, and it goes away when sent.
CREATE TABLE push_deliveries (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    notification_id uuid NOT NULL REFERENCES notifications (id) ON DELETE CASCADE,
    device_id uuid NOT NULL REFERENCES device_tokens (id) ON DELETE CASCADE,
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (notification_id, device_id)
);

CREATE INDEX push_deliveries_next_idx ON push_deliveries (next_attempt_at);

-- Every notice goes in the queue in its own transaction, whichever statement
-- wrote it.
CREATE FUNCTION queue_push() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO push_deliveries (notification_id, device_id)
    SELECT NEW.id, d.id FROM device_tokens d WHERE d.user_id = NEW.user_id;
    RETURN NEW;
END $$;

CREATE TRIGGER notifications_queue_push AFTER INSERT ON notifications
    FOR EACH ROW EXECUTE FUNCTION queue_push();

-- A missing file or tip is null. A trainer checks each one before it is added.
ALTER TABLE exercises ADD COLUMN loop_url text;
ALTER TABLE exercises ADD COLUMN poster_url text;
ALTER TABLE exercises ADD COLUMN cue_en text;
ALTER TABLE exercises ADD COLUMN cue_id text;
ALTER TABLE exercises ADD CONSTRAINT exercises_cue_languages CHECK ((cue_en IS NULL) = (cue_id IS NULL));

CREATE TABLE account_deletion_requests (
    user_id uuid PRIMARY KEY REFERENCES users (id),
    requested_at timestamptz NOT NULL DEFAULT now()
);
