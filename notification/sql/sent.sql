UPDATE shanraq.notifications SET emailed_at=now()
WHERE username=$1 AND event_key=$2
