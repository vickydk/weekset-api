-- trainer_user_id is who trains the session. cover_for is the client's own
-- trainer when another one takes it. cover_consent is null until the client
-- answers, and no answer means no.
ALTER TABLE bookings ADD COLUMN cover_for uuid REFERENCES users (id);
ALTER TABLE bookings ADD COLUMN cover_consent boolean;
ALTER TABLE bookings ADD CONSTRAINT bookings_cover_check CHECK (cover_for IS NULL OR cover_for <> trainer_user_id);
CREATE INDEX bookings_cover_for_idx ON bookings (cover_for) WHERE cover_for IS NOT NULL;
