DROP INDEX IF EXISTS idx_doc_notes_kind;
DROP INDEX IF EXISTS idx_doc_notes_promoted_knowledge;
DROP INDEX IF EXISTS idx_doc_notes_kb_status;

ALTER TABLE doc_notes
    DROP COLUMN IF EXISTS resolved_at,
    DROP COLUMN IF EXISTS resolved_by,
    DROP COLUMN IF EXISTS reanchored_from,
    DROP COLUMN IF EXISTS promoted_target_slug,
    DROP COLUMN IF EXISTS promoted_knowledge_id,
    DROP COLUMN IF EXISTS anchor_text,
    DROP COLUMN IF EXISTS status,
    DROP COLUMN IF EXISTS kind;
