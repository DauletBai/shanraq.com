WITH kinds AS (
    SELECT jsonb_array_elements_text($2::jsonb) AS kind
), expired AS (
    UPDATE shanraq.jobs SET state='failed', finished_at=now()
    WHERE state='running' AND available_at<=now() AND attempts>=max_attempts
      AND kind IN (SELECT kind FROM kinds)
), candidate AS (
    SELECT id FROM shanraq.jobs
    WHERE state IN ('ready','running') AND attempts<max_attempts AND available_at<=now()
      AND kind IN (SELECT kind FROM kinds)
    ORDER BY available_at,id
    FOR UPDATE SKIP LOCKED LIMIT 1
)
UPDATE shanraq.jobs AS job
SET state='running', attempts=attempts+1,
    available_at=now()+$1::bigint * interval '1 millisecond'
FROM candidate WHERE job.id=candidate.id
RETURNING job.id,job.kind,job.payload,job.attempts
