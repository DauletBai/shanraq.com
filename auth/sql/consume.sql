UPDATE shanraq.accounts SET totp_step=$3
WHERE username=$1 AND revision=$2 AND NOT disabled AND totp_key<>'' AND totp_step<$3
RETURNING username
