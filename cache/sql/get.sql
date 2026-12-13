SELECT value FROM shanraq.cache_entries
WHERE key = $1 AND expires_at > statement_timestamp()
