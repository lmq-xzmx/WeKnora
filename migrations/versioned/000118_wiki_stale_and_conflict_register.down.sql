-- Rollback of 000118_wiki_stale_and_conflict_register.
--
-- Drops the added columns. No existing row data is destroyed: the dropped
-- columns only carried values written after this migration (stale marks and
-- adjudication fields). The wiki_page_issues rows themselves — including
-- the ones this migration taught us to key by page_id — are kept.

ALTER TABLE wiki_page_issues DROP INDEX IF EXISTS idx_wiki_page_issues_kb_slug_status;
ALTER TABLE wiki_page_issues DROP INDEX IF EXISTS idx_wiki_page_issues_kb_page;
ALTER TABLE wiki_page_issues DROP COLUMN IF EXISTS authority_note;
ALTER TABLE wiki_page_issues DROP COLUMN IF EXISTS authority_priority;
ALTER TABLE wiki_page_issues DROP COLUMN IF EXISTS page_id;

DROP INDEX IF EXISTS idx_wiki_pages_kb_stale;
ALTER TABLE wiki_pages DROP COLUMN IF EXISTS stale_reason;
ALTER TABLE wiki_pages DROP COLUMN IF EXISTS stale_at;
