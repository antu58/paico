ANALYZE pg_temp.legacy_catalog;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM batches UNION ALL SELECT 1 FROM files UNION ALL SELECT 1 FROM uploads
       UNION ALL SELECT 1 FROM credentials UNION ALL SELECT 1 FROM packed_parts
       UNION ALL SELECT 1 FROM retentions UNION ALL SELECT 1 FROM idempotency) THEN
        RAISE EXCEPTION 'cannot merge a local catalog into a populated file database';
    END IF;
END $$;

INSERT INTO batches (id, namespace, status, producer_type, producer_id, producer_issuer, upload_channel,
    source_device_type, source_device_id, source_reference, source_collected_at, total_bytes,
    created_at, updated_at, completed_at, deleted_actor_type, deleted_actor_id, deleted_actor_issuer, deleted_reason, deleted_at)
SELECT key, b->>'namespace', b->>'status', b#>>'{producer,type}', b#>>'{producer,id}', coalesce(b#>>'{producer,issuer}',''),
    b->>'uploadChannel', coalesce(b#>>'{originalSource,deviceType}',''), coalesce(b#>>'{originalSource,deviceId}',''),
    coalesce(b#>>'{originalSource,reference}',''), (b#>>'{originalSource,collectedAt}')::timestamptz, (b->>'totalBytes')::bigint,
    (b->>'createdAt')::timestamptz, (b->>'updatedAt')::timestamptz, (b->>'completedAt')::timestamptz,
    b#>>'{deleted,actor,type}', b#>>'{deleted,actor,id}', b#>>'{deleted,actor,issuer}', b#>>'{deleted,reason}', (b#>>'{deleted,at}')::timestamptz
FROM (SELECT key, doc AS b FROM pg_temp.legacy_catalog WHERE kind = 'batch') items;

INSERT INTO files (id, batch_id, batch_order, upload_id, item_key, role, group_key, related_item_key,
   sequence_no, segment_start_ms, segment_end_ms, original_name, mime_type, size_bytes,
   expected_checksum_algo, expected_checksum_value, sha256, status, received_bytes, is_packed,
   created_at, updated_at, transfer_completed_at, failure, deleted_actor_type, deleted_actor_id,
   deleted_actor_issuer, deleted_reason, deleted_at,physical_deleted_at)
SELECT items.key, f->>'batchId', ordering.doc::int, f->>'uploadId', f->>'itemKey', f->>'role', coalesce(f->>'groupKey',''), coalesce(f->>'relatedItemKey',''),
   (f->>'sequenceNo')::int,(f->>'segmentStartMs')::bigint,(f->>'segmentEndMs')::bigint,f->>'originalName',f->>'mimeType',(f->>'sizeBytes')::bigint,
   f#>>'{expectedChecksum,algorithm}',f#>>'{expectedChecksum,value}',coalesce(f->>'sha256',''), f->>'status',(f->>'receivedBytes')::bigint,
   coalesce(packed.doc::boolean,false),
   (f->>'createdAt')::timestamptz,(f->>'updatedAt')::timestamptz,(f->>'transferCompletedAt')::timestamptz,coalesce(f->>'failure',''),
   f#>>'{deleted,actor,type}',f#>>'{deleted,actor,id}',f#>>'{deleted,actor,issuer}',f#>>'{deleted,reason}',(f#>>'{deleted,at}')::timestamptz,
   (deleted.doc #>> '{}')::timestamptz
FROM (SELECT key, doc AS f FROM pg_temp.legacy_catalog WHERE kind = 'file') items
LEFT JOIN pg_temp.legacy_catalog ordering ON ordering.kind='order' AND ordering.key=items.key
LEFT JOIN pg_temp.legacy_catalog packed ON packed.kind='packed' AND packed.key=f->>'uploadId'
LEFT JOIN pg_temp.legacy_catalog deleted ON deleted.kind='deleted' AND deleted.key=items.key;

INSERT INTO uploads (id,file_id,status,is_packed,chunk_size_bytes,chunk_count,created_at,updated_at,idle_expires_at,absolute_expires_at,failure)
SELECT items.key,u->>'fileId',u->>'status',coalesce(packed.doc::boolean,false),
    (u->>'chunkSizeBytes')::bigint,(u->>'chunkCount')::int,(u->>'createdAt')::timestamptz,(u->>'updatedAt')::timestamptz,
    (u->>'idleExpiresAt')::timestamptz,(u->>'absoluteExpiresAt')::timestamptz,coalesce(u->>'failure','')
FROM (SELECT key, doc AS u FROM pg_temp.legacy_catalog WHERE kind = 'upload') items
LEFT JOIN pg_temp.legacy_catalog packed ON packed.kind='packed' AND packed.key=items.key;

INSERT INTO packed_parts (upload_id,chunk_index,size_bytes,sha256,received_at)
SELECT key,(part->>'index')::int,(part->>'sizeBytes')::bigint,part->>'sha256',(part->>'receivedAt')::timestamptz
FROM (SELECT key, doc AS part FROM pg_temp.legacy_catalog WHERE kind = 'part') items;

INSERT INTO credentials (token_hash,kind,target_id,subject_type,subject_id,subject_issuer,expires_at,created_at)
SELECT key,g->>'kind',g->>'targetId',g#>>'{subject,type}',g#>>'{subject,id}',coalesce(g#>>'{subject,issuer}',''),
   (g->>'expiresAt')::timestamptz,(g->>'createdAt')::timestamptz
FROM (SELECT key, doc AS g FROM pg_temp.legacy_catalog WHERE kind = 'grant') items;

INSERT INTO retentions (id,file_id,holder_type,holder_id,holder_issuer,holder_label,permanent,expires_at,created_at,updated_at)
SELECT key,r->>'fileId',r#>>'{holder,type}',r#>>'{holder,id}',coalesce(r#>>'{holder,issuer}',''),coalesce(r->>'holderLabel',''),
   coalesce((r->>'permanent')::boolean,false),(r->>'expiresAt')::timestamptz,(r->>'createdAt')::timestamptz,(r->>'updatedAt')::timestamptz
FROM (SELECT key, doc AS r FROM pg_temp.legacy_catalog WHERE kind = 'retention') items;

INSERT INTO idempotency (id,request_hash,batch_id,created_at,expires_at)
SELECT key,r->>'requestHash',b.id, coalesce(nullif((r->>'createdAt')::timestamptz,'0001-01-01'::timestamptz), b.created_at),
   coalesce(nullif((r->>'expiresAt')::timestamptz,'0001-01-01'::timestamptz),'9999-12-31T00:00:00Z'::timestamptz)
FROM (SELECT key, doc AS r FROM pg_temp.legacy_catalog WHERE kind = 'idempotency') items
LEFT JOIN batches b ON b.id=r->>'batchId';
