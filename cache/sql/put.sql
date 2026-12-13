INSERT INTO shanraq.cache_entries (key, value, tags, expires_at)
VALUES ($1, $2, $3::jsonb, statement_timestamp() + $4::bigint * interval '1 microsecond')
ON CONFLICT (key) DO UPDATE SET
    value = excluded.value, tags = excluded.tags, expires_at = excluded.expires_at
