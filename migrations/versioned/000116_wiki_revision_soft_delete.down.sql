-- Rollback of 000116_wiki_revision_soft_delete.
--
-- Dropping the column does NOT restore the hard-delete behaviour: the
-- repository code now issues a soft delete (GORM sets deleted_at because the
-- model carries the field). If you roll this migration back while running
-- that code, the DELETE statements fall back to hard deletes — which is the
-- pre-000116 behaviour and works, at the cost of the recoverability this
-- migration added.
--
-- The rows themselves are NOT deleted by this rollback: the column and its
-- index are dropped, and any rows already soft-deleted become invisible to
-- queries that filter on deleted_at IS NULL.
ALTER TABLE wiki_page_revisions DROP COLUMN IF EXISTS deleted_at;
DROP INDEX IF EXISTS idx_wiki_page_revisions_deleted_at;
