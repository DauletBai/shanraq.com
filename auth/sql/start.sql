WITH issued AS (
    INSERT INTO shanraq.sessions(digest, username, revision, expires_at, idle_until)
    SELECT $1, username, revision, $4, $5 FROM shanraq.accounts
    WHERE username=$2 AND revision=$3 AND NOT disabled
    FOR SHARE
    RETURNING username
), rotated AS (
    DELETE FROM shanraq.sessions WHERE digest=$6 AND EXISTS (SELECT FROM issued)
)
SELECT username FROM issued
