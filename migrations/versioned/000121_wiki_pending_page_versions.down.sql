-- Rollback of 000121_wiki_pending_page_versions.
--
-- Drops the table. The pending rows only ever held content that was never
-- published, so nothing a reader has seen is destroyed. The live pages are
-- untouched by this migration in either direction.

DROP TABLE IF EXISTS wiki_pending_page_versions;
