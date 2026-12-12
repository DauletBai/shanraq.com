INSERT INTO shanraq.notifications(username, event_key, subject, body)
VALUES ($1, $2, $3, $4)
ON CONFLICT (username, event_key) DO UPDATE SET event_key = EXCLUDED.event_key
RETURNING emailed_at IS NULL
