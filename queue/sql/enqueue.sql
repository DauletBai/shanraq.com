INSERT INTO shanraq.jobs(kind, payload, dedup_key, available_at, max_attempts)
VALUES ($1, $2::jsonb, NULLIF($3, ''), $4, $5)
ON CONFLICT (dedup_key) DO NOTHING
