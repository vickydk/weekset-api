-- load stays as it was written. load_kg is the same number for comparing. It is
-- NULL for an old load that is not a number, and those rows are listed below.
ALTER TABLE session_log_sets ADD COLUMN load_kg numeric(5, 2);
ALTER TABLE session_log_sets ADD COLUMN exercise_key text;

UPDATE session_log_sets SET
    exercise_key = lower(btrim(regexp_replace(exercise_name, '\s+', ' ', 'g'))),
    load_kg = CASE WHEN btrim(load) ~ '^\d{1,3}([.,]\d{1,2})?$' THEN replace(btrim(load), ',', '.')::numeric END;

ALTER TABLE session_log_sets ALTER COLUMN exercise_key SET NOT NULL;

DO $$
DECLARE
    bad record;
BEGIN
    FOR bad IN SELECT id FROM session_log_sets WHERE load_kg IS NULL LOOP
        RAISE NOTICE 'session_log_sets % has a load that is not a number', bad.id;
    END LOOP;
END $$;
