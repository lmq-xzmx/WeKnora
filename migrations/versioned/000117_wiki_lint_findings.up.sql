-- Migration: 000117_wiki_lint_findings
-- Description: Lint findings ledger — the missing write side of the
--              "lint drives rebuild" loop.
--
-- Why this table exists
-- --------------------
-- The wiki lint service detects five classes of structural problem
-- (orphan_page / broken_link / stale_ref / missing_cross_ref /
-- empty_content), but it never persisted them: wiki_lint.go has no
-- CreateIssue call anywhere. The only ledger in the system
-- (wiki_page_issues) is written exclusively by the agent's
-- wiki_flag_issue tool, so system-detected findings never reached any
-- ledger at all — the "lint drives rebuild" loop the design document
-- describes had no data to drive it with.
--
-- This table is the write side of that loop. It is deliberately NOT
-- merged into wiki_page_issues: the two carry disjoint vocabularies
-- (lint speaks in structural checks, the agent speaks in semantic
-- flags), and wiki_page_issues.issue_type is a free-form varchar(50)
-- that gives no room to tell them apart. Mixing them would make
-- "route each finding to the right handler" impossible.
--
-- Relationship to wiki_page_issues (kept for P2-2): both tables carry
-- knowledge_base_id + a page reference, so the two ledgers can be
-- joined later when the conflict register (which needs an authority
-- ranking) is built. That join is why page_id is a first-class column
-- here rather than being folded into the slug.
--
-- Fingerprint and lifecycle
-- ------------------------
-- A finding is identified by (knowledge_base_id, fingerprint), where
-- fingerprint = sha256(issue_type | page_slug | target_slug). That makes
-- re-running lint idempotent: the same problem found again updates
-- last_seen_at instead of creating a duplicate row, and a problem that
-- has disappeared can be closed by comparing the fingerprints seen in
-- the latest run against the rows still marked open.
--
-- The unique index is partial (status = 'open') so a closed finding can
-- be reopened later without colliding with its own history — reopening
-- is a real case: the same broken link can break again after a fix.

DO $$ BEGIN RAISE NOTICE '[Migration 000117] Creating wiki_lint_findings ledger'; END $$;

CREATE TABLE IF NOT EXISTS wiki_lint_findings (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    -- Page reference: the page the finding is about. Kept as a separate
    -- column (not folded into slug) so P2-2 can join this ledger with
    -- wiki_page_issues without re-parsing slugs.
    page_id           VARCHAR(36) NOT NULL DEFAULT '',
    slug              VARCHAR(255) NOT NULL DEFAULT '',
    -- TargetSlug names the OTHER page involved (the broken link target,
    -- the stale knowledge id, the entity that should have been linked).
    -- Empty for findings that concern a single page.
    target_slug       VARCHAR(255) NOT NULL DEFAULT '',
    issue_type        VARCHAR(50) NOT NULL,
    severity          VARCHAR(20) NOT NULL DEFAULT 'warning',
    -- Processing status of the FINDING (not of the page):
    --   open     — detected, not yet handled
    --   resolved — no longer detected in the latest lint run, or fixed
    --   ignored  — deliberately not handled by a human
    status            VARCHAR(20) NOT NULL DEFAULT 'open',
    description       TEXT NOT NULL DEFAULT '',
    auto_fixable      BOOLEAN NOT NULL DEFAULT FALSE,
    fingerprint       VARCHAR(64) NOT NULL,
    first_seen_at     TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    last_seen_at      TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    resolved_at       TIMESTAMP WITH TIME ZONE,
    created_at        TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE wiki_lint_findings IS
    'Ledger of wiki lint findings (structural checks). Distinct from wiki_page_issues (semantic flags raised by the agent).';

COMMENT ON COLUMN wiki_lint_findings.status IS
    'Finding processing state: open / resolved / ignored. Not the page status.';

COMMENT ON COLUMN wiki_lint_findings.fingerprint IS
    'sha256(issue_type | page_slug | target_slug) — identity of the finding within a KB.';

-- One open row per finding per KB. Partial on status='open' so a
-- resolved finding can be reopened later without colliding with its
-- own history.
CREATE UNIQUE INDEX IF NOT EXISTS idx_wiki_lint_findings_open_fingerprint
    ON wiki_lint_findings (knowledge_base_id, fingerprint)
    WHERE status = 'open';

-- The read path of P1-3 (feed open findings back into the ingest
-- prompts) filters by KB + status; the lint write path needs the same
-- lookup to decide which rows to refresh.
CREATE INDEX IF NOT EXISTS idx_wiki_lint_findings_kb_status
    ON wiki_lint_findings (knowledge_base_id, status);

-- Per-type lookups: the backfill prompt builder asks for "the open
-- broken_link findings of this KB" and similar.
CREATE INDEX IF NOT EXISTS idx_wiki_lint_findings_kb_type_status
    ON wiki_lint_findings (knowledge_base_id, issue_type, status);

-- Joining the two ledgers later (P2-2) needs page_id.
CREATE INDEX IF NOT EXISTS idx_wiki_lint_findings_kb_page
    ON wiki_lint_findings (knowledge_base_id, page_id)
    WHERE page_id <> '';
