-- Audit for foreign keys without a valid supporting index in PostgreSQL.
-- A supporting index is valid, non-partial, non-expression, and has the FK
-- columns as its leftmost key columns. A matching primary index is accepted.
SELECT
    c.conrelid::regclass AS table_name,
    c.conname AS foreign_key_name,
    pg_get_constraintdef(c.oid) AS constraint_definition
FROM pg_constraint c
WHERE c.contype = 'f'
  AND NOT EXISTS (
      SELECT 1
      FROM pg_index i
      WHERE i.indrelid = c.conrelid
        AND i.indisvalid
        AND i.indpred IS NULL
        AND i.indexprs IS NULL
        AND i.indnkeyatts >= array_length(c.conkey, 1)
        AND c.conkey = (i.indkey::smallint[])[1:array_length(c.conkey, 1)]
  )
ORDER BY table_name, foreign_key_name;
