SELECT a.username, a.roles, a.permissions, a.revision
FROM shanraq.sessions AS s JOIN shanraq.accounts AS a ON a.username=s.username
WHERE s.digest=$1 AND s.idle_until>$2 AND s.expires_at>$2
  AND s.revision=a.revision AND NOT a.disabled
