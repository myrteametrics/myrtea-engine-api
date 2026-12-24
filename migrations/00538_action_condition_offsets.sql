-- Action conditions: convert the former fixed-slot format ({"t": {...}, "t_minus_1": {...}})
-- stored in the rule versions to the offset format ({"slots": [{"offset": 0, ...}, {"offset": 1, ...}]}).
-- The engine still reads the former format, this migration only removes the need to resave each rule.
-- It is idempotent: an actionCondition that already holds "slots" is left untouched.

-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION pg_temp.migrate_action_condition(ac jsonb) RETURNS jsonb AS
$$
SELECT CASE
           WHEN jsonb_typeof(ac) <> 'object' OR ac ? 'slots' THEN ac
           ELSE jsonb_build_object('slots', COALESCE((SELECT jsonb_agg(s ORDER BY off)
                                                      FROM (SELECT ac -> 't' || '{"offset": 0}'::jsonb AS s, 0 AS off
                                                            WHERE jsonb_typeof(ac -> 't') = 'object'
                                                            UNION ALL
                                                            SELECT ac -> 't_minus_1' || '{"offset": 1}'::jsonb, 1
                                                            WHERE jsonb_typeof(ac -> 't_minus_1') = 'object') x),
                                                     '[]'::jsonb))
           END
$$ LANGUAGE sql IMMUTABLE;

CREATE FUNCTION pg_temp.migrate_rule_data(d jsonb) RETURNS jsonb AS
$$
SELECT jsonb_set(d, '{cases}',
                 (SELECT jsonb_agg(CASE
                                       WHEN jsonb_typeof(c -> 'actions') = 'array' THEN
                                           jsonb_set(c, '{actions}', COALESCE(
                                                   (SELECT jsonb_agg(CASE
                                                                         WHEN jsonb_typeof(a -> 'actionCondition') = 'object'
                                                                             THEN jsonb_set(a, '{actionCondition}', pg_temp.migrate_action_condition(a -> 'actionCondition'))
                                                                         ELSE a END ORDER BY aord)
                                                    FROM jsonb_array_elements(c -> 'actions') WITH ORDINALITY AS t(a, aord)),
                                                   '[]'::jsonb))
                                       ELSE c END ORDER BY cord)
                  FROM jsonb_array_elements(d -> 'cases') WITH ORDINALITY AS u(c, cord)))
$$ LANGUAGE sql IMMUTABLE;

UPDATE rule_versions_v1
SET data = pg_temp.migrate_rule_data(data::jsonb)::json
WHERE jsonb_typeof(data::jsonb -> 'cases') = 'array'
  AND data::text LIKE '%actionCondition%'
  AND (data::text LIKE '%"t_minus_1"%' OR data::text ~ '"actionCondition"\s*:\s*\{\s*"t"');
-- +goose StatementEnd

-- +goose Down
-- Best effort: only the offsets 0 and 1 can be expressed in the former format.
-- +goose StatementBegin
CREATE FUNCTION pg_temp.unmigrate_action_condition(ac jsonb) RETURNS jsonb AS
$$
SELECT CASE
           WHEN jsonb_typeof(ac) <> 'object' OR NOT ac ? 'slots' THEN ac
           ELSE COALESCE((SELECT jsonb_object_agg(CASE (s ->> 'offset')::int WHEN 0 THEN 't' ELSE 't_minus_1' END, s - 'offset')
                          FROM jsonb_array_elements(ac -> 'slots') AS s
                          WHERE (s ->> 'offset')::int IN (0, 1)), '{}'::jsonb)
           END
$$ LANGUAGE sql IMMUTABLE;

CREATE FUNCTION pg_temp.unmigrate_rule_data(d jsonb) RETURNS jsonb AS
$$
SELECT jsonb_set(d, '{cases}',
                 (SELECT jsonb_agg(CASE
                                       WHEN jsonb_typeof(c -> 'actions') = 'array' THEN
                                           jsonb_set(c, '{actions}', COALESCE(
                                                   (SELECT jsonb_agg(CASE
                                                                         WHEN jsonb_typeof(a -> 'actionCondition') = 'object'
                                                                             THEN jsonb_set(a, '{actionCondition}', pg_temp.unmigrate_action_condition(a -> 'actionCondition'))
                                                                         ELSE a END ORDER BY aord)
                                                    FROM jsonb_array_elements(c -> 'actions') WITH ORDINALITY AS t(a, aord)),
                                                   '[]'::jsonb))
                                       ELSE c END ORDER BY cord)
                  FROM jsonb_array_elements(d -> 'cases') WITH ORDINALITY AS u(c, cord)))
$$ LANGUAGE sql IMMUTABLE;

UPDATE rule_versions_v1
SET data = pg_temp.unmigrate_rule_data(data::jsonb)::json
WHERE jsonb_typeof(data::jsonb -> 'cases') = 'array'
  AND data::text LIKE '%"slots"%';
-- +goose StatementEnd
