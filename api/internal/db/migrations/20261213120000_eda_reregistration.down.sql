DROP INDEX IF EXISTS idx_eda_processes_retry_token;
ALTER TABLE eda_processes
    DROP COLUMN IF EXISTS retry_token_hash,
    DROP COLUMN IF EXISTS retry_used_at,
    DROP COLUMN IF EXISTS retry_attempt;
