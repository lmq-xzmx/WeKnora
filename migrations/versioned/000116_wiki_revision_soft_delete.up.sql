-- Migration: 000116_wiki_revision_soft_delete
-- Description: Make wiki page revisions soft-deletable so that deleting a
--              wiki page no longer destroys its content history.
--
-- Why this migration exists
-- -------------------------
-- Deleting a wiki page used to hard-delete every snapshot of its content
-- (wikiPageService.DeletePage → repo.DeleteRevisionsByPage → a physical
-- DELETE). The page row itself survived as a soft delete, so the *current*
-- content was technically recoverable with SQL, but every historical version
-- was destroyed — and the repository has no Unscoped/Restore path, so there
-- was no product-level way back.
--
-- The path that triggers it is not theoretical: AutoFix's stale_ref branch
-- deletes a wiki page whenever none of its source documents are alive
-- (wiki_lint.go). Production (43410253) carries 450 such soft-deleted
-- pages, so an AutoFix misjudgement has been silently destroying snapshot
-- history on a live system.
--
-- With a deleted_at column, GORM's Delete() becomes a soft delete: the
-- snapshot rows survive for forensics and restoration, and the wiki can
-- recover a misjudged deletion instead of treating it as permanent.
--
-- Storage note: revisions are the bulkiest rows the wiki stores. This
-- migration trades some storage for recoverability — deliberately, since an
-- unrecoverable content loss is worse than disk. The hard retention cap
-- (200 versions per page) still hard-deletes, so storage stays bounded.

DO $$ BEGIN RAISE NOTICE '[Migration 000116] Adding deleted_at to wiki_page_revisions'; END $$;

-- Add deleted_at to wiki_page_revisions.
--
-- IF NOT EXISTS keeps this idempotent: environments where the column was
-- already added out-of-band (or by AutoMigrate in tests) skip cleanly.
ALTER TABLE wiki_page_revisions
    ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;

-- Index for the soft-deleted lookup: "show me the snapshots of a deleted
-- page" is the recovery path this migration exists to enable, and without an
-- index it degrades into a sequential scan over the whole table.
CREATE INDEX IF NOT EXISTS idx_wiki_page_revisions_deleted_at
    ON wiki_page_revisions (deleted_at)
    WHERE deleted_at IS NOT NULL;
