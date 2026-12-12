SELECT s.device_id, s.device_label, s.started_at, s.last_seen, s.digest=$2
FROM shanraq.sessions s JOIN shanraq.accounts a USING (username)
WHERE s.username=$1 AND s.revision=a.revision AND NOT a.disabled
  AND s.idle_until>$3 AND s.expires_at>$3
ORDER BY s.last_seen DESC
