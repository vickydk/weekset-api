DROP TABLE solo_log_sets;
DROP TABLE solo_logs;
DELETE FROM solo_plan_items WHERE exercise_id IS NULL;
ALTER TABLE solo_plan_items DROP CONSTRAINT solo_plan_items_one_exercise;
ALTER TABLE solo_plan_items DROP COLUMN custom_name;
ALTER TABLE solo_plan_items ALTER COLUMN exercise_id SET NOT NULL;
