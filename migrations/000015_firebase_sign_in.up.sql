-- Firebase keeps the passwords and the sessions. An account from before has no
-- firebase_id until the person signs in with the same confirmed email.
ALTER TABLE users ADD COLUMN firebase_id text;
CREATE UNIQUE INDEX users_firebase_id_key ON users (firebase_id);

ALTER TABLE users DROP COLUMN password_hash;
DROP TABLE password_resets;
DROP TABLE refresh_tokens;
