DROP INDEX bookings_cover_for_idx;
ALTER TABLE bookings DROP CONSTRAINT bookings_cover_check;
ALTER TABLE bookings DROP COLUMN cover_consent;
ALTER TABLE bookings DROP COLUMN cover_for;
