SELECT seq,id,username,filename,media_type,byte_size,is_public,width,height,created_at
FROM shanraq.files WHERE username=$1 AND ($2::bigint=0 OR seq<$2)
ORDER BY seq DESC LIMIT 21
