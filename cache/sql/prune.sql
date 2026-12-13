DELETE FROM shanraq.cache_entries WHERE expires_at <= statement_timestamp()
