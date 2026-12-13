DELETE FROM shanraq.rate_limits
WHERE full_at_us <= (extract(epoch FROM statement_timestamp()) * 1000000)::bigint
