SELECT seq,id,username,filename,media_type,byte_size,is_public,width,height,created_at
FROM shanraq.files WHERE id=$1
