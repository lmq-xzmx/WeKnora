-- Migration: 000121_wiki_pending_page_versions
-- Description: 「待发布版本」—— 已发布页被重新生成时，新内容先存这里，人工批准后才替换线上内容。
--
-- 为什么需要
-- ----------
-- P1-5 的发布闸门（wiki_config.require_review）目前只对**新建页**有效：
-- 新页建成 draft，等人批准。而**已发布页被重新生成**时，ingest 是原地覆盖
-- （UpdatePage），线上内容当场换掉，没有人能复核 —— 实测（开发机，真实
-- ingest）：闸门开着，日志还报「4 页留在草稿等人工」，实际上全库 draft 行数
-- 为 0，那 4 页都是已发布页，内容直接上线了。
--
-- 也就是说：闸门在最需要它的地方（改动已有内容）是不生效的。
--
-- 两种朴素修法都不行：
--
--   - 把更新中的页退回 draft：读者会**看不到这一页**（内容已被覆盖），
--     复核期间页面对读者隐身 —— 在自维护 wiki 里这是扰民。
--   - 什么都不做：新内容未复核就上线。
--
-- 所以引入「待发布版本」：线上内容保持不动（读者看到的永远是上一个已批准
-- 的版本），新内容存进这张表；人批准时再原子替换，并把被替换的旧内容作为
-- 快照存进 wiki_page_revisions（历史不丢）。
--
-- 为什么不复用 wiki_page_revisions
-- ------------------------------
-- revisions 是**历史**（已发布过的版本），有版本号、有软删、有硬上限清理；
-- 待发布版本是**待办**（还没生效的内容）。两者的生命周期、清理策略、
-- 版本语义都不同，混在一张表里会让「历史」被「待办」的清理策略误伤。

DO $$ BEGIN RAISE NOTICE '[Migration 000121] Creating wiki pending page versions'; END $$;

CREATE TABLE IF NOT EXISTS wiki_pending_page_versions (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    -- 被更新的那一页。page_id 为空表示该页在生成期间被删了 —— 这种行
    -- 无法批准（没有可替换的目标），批准时会报错并要求先丢弃。
    page_id           VARCHAR(36) NOT NULL DEFAULT '',
    slug              VARCHAR(255) NOT NULL,
    -- 生成这一版时的线上版本号。批准时用它判断「线上内容有没有在
    -- 待审期间又变过」—— 变了也要能批，但要让人知道。
    base_version      INT NOT NULL DEFAULT 0,
    title             TEXT NOT NULL DEFAULT '',
    content           TEXT NOT NULL DEFAULT '',
    summary           TEXT NOT NULL DEFAULT '',
    page_type         VARCHAR(50) NOT NULL DEFAULT '',
    source_refs       JSONB NOT NULL DEFAULT '[]'::jsonb,
    chunk_refs        JSONB NOT NULL DEFAULT '[]'::jsonb,
    -- 这一版为什么被暂存（自动生成的？回灌修复的？），给人看。
    note              TEXT NOT NULL DEFAULT '',
    status            VARCHAR(20) NOT NULL DEFAULT 'pending',
    created_at        TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE wiki_pending_page_versions IS
    'Generated page versions waiting for human approval (P1-5 gate for updates of already-published pages).';

COMMENT ON COLUMN wiki_pending_page_versions.status IS
    'pending / approved / rejected.';

-- 一个页最多留一个待发布版本：重复生成时新的覆盖旧的，否则待审列表会被
-- 同一页的多个版本淹掉。
CREATE UNIQUE INDEX IF NOT EXISTS idx_wiki_pending_page_versions_kb_slug
    ON wiki_pending_page_versions (knowledge_base_id, slug)
    WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS idx_wiki_pending_page_versions_kb_status
    ON wiki_pending_page_versions (knowledge_base_id, status);

CREATE INDEX IF NOT EXISTS idx_wiki_pending_page_versions_page
    ON wiki_pending_page_versions (knowledge_base_id, page_id);
