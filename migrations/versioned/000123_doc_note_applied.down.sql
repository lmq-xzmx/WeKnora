ALTER TABLE doc_notes
    DROP COLUMN IF EXISTS applied_block_id,
    DROP COLUMN IF EXISTS applied_at;
