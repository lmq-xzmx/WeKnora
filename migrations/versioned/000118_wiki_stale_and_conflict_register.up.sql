-- Migration: 000118_wiki_stale_and_conflict_register
-- Description: 两张表的字段补齐 —— 页面「过期」标记 + 冲突登记簿的裁决字段。
--
-- 为什么现在做
-- ------------
-- D1 拍板：Wiki 服务「浏览 + Agent」。这意味着 wiki 页不再只是给人读的
-- 说明书，而是**会被 Agent 当成依据引用**。于是两个原本「可选」的诉求
-- 变成真实风险：
--
--   1. 过期内容照样被浏览/引用，且以同样的语气被当成权威（→ stale 标记）
--   2. 两份说法冲突时没人裁决（→ 冲突登记簿 + 权威优先级）
--
-- P2-1（状态机）
-- ----------------
-- 设计上**不新增 status 值**。draft / published / archived 描述的是
-- 生命周期（这页在不在），stale / contested 描述的是**可信度**（这页还对
-- 不对）—— 两者是正交的：「已发布但过期」「草稿但有争议」都成立。
-- 把可信度塞进 status 会让这两个维度互相覆盖（stale 页一发布就变回
-- published），所以这里用独立列表达。
--
-- P2-2（冲突登记簿）
-- ----------------
-- wiki_page_issues 原本只有 slug，缺 page_id —— 关联键不齐，就没法和
-- wiki_lint_findings 按 (knowledge_base_id, page_id) 对账（P1-2 已经把
-- page_id 做成 wiki_lint_findings 的一等列，就是为这一步预留的）。
-- 这次补上 page_id，并加上裁决字段：
--   authority_priority — 同一页有多条冲突时按它排序（越大越优先处理）
--   authority_note    — 裁决依据（谁更权威、依据是什么）
--
-- 为什么不加唯一约束
-- ----------------
-- 生产上 wiki_page_issues 已有存量行；加 partial unique index 可能在
-- 迁移瞬间因为历史重复而失败。去重放在写入侧做（同一 (kb, slug,
-- issue_type) 的 pending 行复用而不是新增），行为可控、可回滚。

DO $$ BEGIN RAISE NOTICE '[Migration 000118] Adding wiki stale marks and conflict-register fields'; END $$;

-- ---------------------------------------------------------------------
-- wiki_pages：过期标记
-- ---------------------------------------------------------------------
ALTER TABLE wiki_pages ADD COLUMN IF NOT EXISTS stale_at TIMESTAMP WITH TIME ZONE;
ALTER TABLE wiki_pages ADD COLUMN IF NOT EXISTS stale_reason VARCHAR(100) NOT NULL DEFAULT '';

COMMENT ON COLUMN wiki_pages.stale_at IS
    'Set when the page content may no longer match its sources (source document updated but the page was not regenerated). NULL = fresh.';

COMMENT ON COLUMN wiki_pages.stale_reason IS
    'Why the page was marked stale: source_updated / manual / lint. Empty when fresh.';

-- 刷新页面的路径要能只挑出「过期页」做补偿重生成。
CREATE INDEX IF NOT EXISTS idx_wiki_pages_kb_stale
    ON wiki_pages (knowledge_base_id, stale_at)
    WHERE deleted_at IS NULL;

-- ---------------------------------------------------------------------
-- wiki_page_issues：冲突登记簿
-- ---------------------------------------------------------------------
ALTER TABLE wiki_page_issues ADD COLUMN IF NOT EXISTS page_id VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE wiki_page_issues ADD COLUMN IF NOT EXISTS authority_priority INT NOT NULL DEFAULT 0;
ALTER TABLE wiki_page_issues ADD COLUMN IF NOT EXISTS authority_note TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN wiki_page_issues.page_id IS
    'Page reference — the join key with wiki_lint_findings (knowledge_base_id + page_id). Empty for legacy rows written before this migration.';

COMMENT ON COLUMN wiki_page_issues.authority_priority IS
    'Adjudication priority: higher wins when one page carries several conflicting issues. Default 0 = unranked.';

COMMENT ON COLUMN wiki_page_issues.authority_note IS
    'Adjudication rationale — which side is authoritative and why.';

-- 与 lint 台账对账用。
CREATE INDEX IF NOT EXISTS idx_wiki_page_issues_kb_page
    ON wiki_page_issues (knowledge_base_id, page_id)
    WHERE deleted_at IS NULL;

-- 浏览面要回答「这一页有没有未裁决的争议」—— 按页聚合。
CREATE INDEX IF NOT EXISTS idx_wiki_page_issues_kb_slug_status
    ON wiki_page_issues (knowledge_base_id, slug, status)
    WHERE deleted_at IS NULL;
