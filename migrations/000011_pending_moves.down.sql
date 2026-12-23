DROP TABLE booking_moves;
ALTER TABLE bookings DROP COLUMN no_show_counts;
ALTER TABLE bookings DROP COLUMN late_cancel_counts;
ALTER TABLE bookings DROP COLUMN cancel_cutoff_hours;
