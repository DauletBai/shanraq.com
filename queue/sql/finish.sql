UPDATE shanraq.jobs
SET state=CASE WHEN $3 THEN 'done' WHEN attempts>=max_attempts THEN 'failed' ELSE 'ready' END,
    finished_at=CASE WHEN $3 OR attempts>=max_attempts THEN now() ELSE NULL END,
    available_at=now()+$4::bigint * interval '1 second'
WHERE id=$1 AND state='running' AND attempts=$2 AND available_at>now()
