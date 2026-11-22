-- Rollback of 000120_wiki_lint_finding_ignore.
--
-- Drops the note column and restores the original partial unique index
-- (open only). The note column only ever carried text written after this
-- migration, so dropping it destroys no pre-existing data. Rows marked
-- 'ignored' stay in the table — they become plain non-open rows again.

DROP INDEX IF EXISTS idx_wiki_lint_findings_open_fingerprint;

CREATE UNIQUE INDEX IF NOT EXISTS idx_wiki_lint_findings_open_fingerprint
    ON wiki_lint_findings (knowledge_base_id, fingerprint)
    WHERE status = 'open';

ALTER TABLE wiki_lint_findings DROP COLUMN IF EXISTS note;
