INSERT INTO shanraq.accounts(username, password_hash, roles)
VALUES ($1, $2, $3::jsonb)
ON CONFLICT (username) DO NOTHING
