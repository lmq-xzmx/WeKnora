-- Rollback of 000119_doc_notes.
--
-- Drops the annotation table. The rows go with it: annotations are
-- conversation, not document content, and nothing in the system references
-- them. The documents they pointed at are untouched.

DROP INDEX IF EXISTS idx_doc_notes_user_created;
DROP INDEX IF EXISTS idx_doc_notes_parent;
DROP INDEX IF EXISTS idx_doc_notes_target;
DROP TABLE IF EXISTS doc_notes;
