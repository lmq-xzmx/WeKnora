-- Migration: 000119_doc_notes
-- Description: Document annotations — a discussion thread attached to a
--              block of a document.
--
-- Why this table exists
-- --------------------
-- WeKnora's documents are edited. A knowledge base document or a wiki page
-- is written once by the ingest pipeline and then revised by agents and
-- people, which means a comment about "paragraph 12" is worthless the
-- moment a paragraph is inserted above it — the note silently re-points at
-- whatever now occupies slot 12.
--
-- So a note does not anchor to a position. It anchors to a *block*, and the
-- block is identified by a hash of its normalized text (block_id). Inserting
-- a paragraph does not change the id of any other paragraph, because their
-- text did not change.
--
-- start_offset / end_offset are kept only as an advisory hint for
-- highlighting the exact selected range inside the block. They are not part
-- of the identity and the UI falls back to highlighting the whole block
-- when the offsets no longer line up with the text.
--
-- Threading
-- ---------
-- parent_id makes notes a thread: empty means a root note, non-empty means
-- a reply to that root. A reply copies the root's anchor (block_id, quote,
-- offsets) at write time, so a thread always renders as one unit next to
-- its block and the read path stays a single query.
--
-- Multi-tenancy
-- -------------
-- Every row carries tenant_id AND knowledge_base_id. The tenant is the
-- workspace that OWNS the annotated document, not the workspace of the
-- person who wrote the note — a note written by a reader of a shared KB
-- must stay visible to every other reader of that document, which is the
-- whole point of annotating a shared document.
--
-- user_name is a denormalized snapshot of the author's display name at
-- write time. A note must keep reading the way it was written even after
-- the author renames their account or leaves the workspace.

DO $$ BEGIN RAISE NOTICE '[Migration 000119] Creating doc_notes table'; END $$;

CREATE TABLE IF NOT EXISTS doc_notes (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    -- Which carrier the note is attached to ('knowledge' | 'wiki_page').
    -- A plain column, not an enum: a new carrier can be introduced without
    -- a schema migration.
    target_type       VARCHAR(32) NOT NULL DEFAULT 'knowledge',
    -- Identifier of the annotated content within its kind.
    target_id         VARCHAR(128) NOT NULL DEFAULT '',
    -- Stable content-derived id of the annotated block.
    block_id          VARCHAR(64) NOT NULL DEFAULT '',
    -- Excerpt of the annotated text, for display in the note list.
    quote             TEXT NOT NULL DEFAULT '',
    -- Character offsets of the selection inside the block. Advisory only.
    start_offset      INTEGER NOT NULL DEFAULT 0,
    end_offset        INTEGER NOT NULL DEFAULT 0,
    -- The note body.
    content           TEXT NOT NULL DEFAULT '',
    -- Thread root. Empty means this note is a root note.
    parent_id         VARCHAR(36) NOT NULL DEFAULT '',
    -- Author's user id (JWT principal) and display name snapshot.
    user_id           VARCHAR(64) NOT NULL DEFAULT '',
    user_name         VARCHAR(100) NOT NULL DEFAULT '',
    created_at        TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE doc_notes IS
    'Annotations attached to a block of a document. Anchored by content hash (block_id) so inserting a paragraph does not move existing notes.';

COMMENT ON COLUMN doc_notes.block_id IS
    'Hash of the annotated block''s normalized text. Identity of the anchor — not a position.';

COMMENT ON COLUMN doc_notes.parent_id IS
    'Thread root note id. Empty means this note is a root note; non-empty means a reply.';

COMMENT ON COLUMN doc_notes.tenant_id IS
    'Workspace that OWNS the annotated document (not necessarily the author''s workspace).';

-- The read path: list the threads of one target. Ordered by creation so
-- the list renders in the order the discussion happened.
CREATE INDEX IF NOT EXISTS idx_doc_notes_target
    ON doc_notes (tenant_id, knowledge_base_id, target_type, target_id, created_at);

-- The thread path: fetch the replies of a root note.
CREATE INDEX IF NOT EXISTS idx_doc_notes_parent
    ON doc_notes (tenant_id, parent_id);

-- The rate-limit path: count a user's recent writes.
CREATE INDEX IF NOT EXISTS idx_doc_notes_user_created
    ON doc_notes (tenant_id, user_id, created_at);
