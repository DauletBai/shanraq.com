WITH changed AS (
    UPDATE shanraq.accounts
    SET password_hash=$3, roles=$4::jsonb, permissions=$5::jsonb, disabled=$6, revision=revision+1,
        email=$7, totp_key=$8, rescue_hash=$9,
        totp_step=CASE WHEN totp_key=$8 THEN GREATEST(totp_step,$10) ELSE $10 END
    WHERE username=$1 AND revision=$2
    RETURNING username
), revoked AS (
    DELETE FROM shanraq.sessions WHERE username IN (SELECT username FROM changed)
)
SELECT username FROM changed
