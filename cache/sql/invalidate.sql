DELETE FROM shanraq.cache_entries
WHERE tags ?| ARRAY(SELECT jsonb_array_elements_text($1::jsonb))
