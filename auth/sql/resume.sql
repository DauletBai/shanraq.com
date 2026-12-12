UPDATE shanraq.sessions AS s
SET last_seen=GREATEST(s.last_seen, $2::timestamptz), idle_until=LEAST(s.expires_at, GREATEST(s.idle_until, $3::timestamptz))
FROM shanraq.accounts AS a
WHERE s.digest=$1 AND s.idle_until>$2 AND s.expires_at>$2
  AND s.username=a.username AND s.revision=a.revision AND NOT a.disabled
RETURNING a.username, a.roles, a.permissions, a.revision
