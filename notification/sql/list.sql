SELECT id, subject, body, created_at, read_at
FROM shanraq.notifications
WHERE username=$1 AND ($2::bigint=0 OR id<$2)
ORDER BY id DESC LIMIT 21
