DELETE FROM shanraq.sessions WHERE username=$1 AND device_id=$2 AND digest<>$3
RETURNING username
