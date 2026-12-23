-- low_noticed_seq is the opening or added row that the last low notice was for,
-- so one top-up gives one notice. until_noticed is the same for the date.
ALTER TABLE client_balances ADD COLUMN low_noticed_seq bigint;
ALTER TABLE client_balances ADD COLUMN until_noticed date;
