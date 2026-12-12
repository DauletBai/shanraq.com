UPDATE shanraq.notifications SET read_at=COALESCE(read_at, now())
WHERE username=$1 AND id=$2
