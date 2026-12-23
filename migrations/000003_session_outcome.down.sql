DROP TABLE trainer_policies;

ALTER TABLE bookings DROP COLUMN outcome_at;
ALTER TABLE bookings DROP COLUMN cancelled_by;
ALTER TABLE bookings DROP COLUMN counts_session;

UPDATE bookings SET status = 'cancelled' WHERE status IN ('late_cancelled', 'no_show');
ALTER TABLE bookings DROP CONSTRAINT bookings_status_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_status_check CHECK (status IN (
    'requested', 'confirmed', 'declined', 'cancelled', 'completed'
));
