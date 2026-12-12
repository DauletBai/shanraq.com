WITH changed AS (
    UPDATE shanraq.accounts
    SET password_hash=$3, roles=$4::jsonb, permissions=$5::jsonb, disabled=$6, revision=revision+1
    WHERE username=$1 AND revision=$2
    RETURNING username
), revoked AS (
    DELETE FROM shanraq.sessions WHERE username IN (SELECT username FROM changed)
)
SELECT username FROM changed
