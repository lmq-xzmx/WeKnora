-- Migration: 000120_wiki_lint_finding_ignore
-- Description: 给 lint 台账补「人工忽略」的能力 —— 误报可以关掉，且不会被下一轮 lint 复活。
--
-- 为什么现在做
-- ------------
-- wiki_lint_findings.status 的注释里写着三个值：open / resolved / ignored，
-- 其中 ignored 的说明是「deliberately not handled by a human」，
-- ResolveMissing 里也明确写了「人工作出的明确决定优先于 lint 一轮」。
-- 但**全仓没有任何代码能把一行设成 ignored** —— 这个状态定义了却够不着。
--
-- 后果不是「少一个功能」，而是**自维护闭环被自己的噪声堵住**：
--
--   1. lint 是启发式检查，必然有误报。没有「这条是误报」的出口，
--      误报就会永远留在台账里（开发机实测：5371 页的库挂着 715 条 open）。
--   2. 更糟的是 P1-3 会把 **open 的发现回灌进 ingest 提示词** ——
--      误报不只是噪声，它会**持续污染 wiki 的生成质量**，而生成质量下降
--      又会产生更多 lint 发现：越用越吵，而不是越用越自整理。
--
-- 两处改动
-- ----------
-- 1. note 列：记录「为什么忽略」（误报？有意为之？），否则下一次看到它的人
--    还得重新判断一遍，等于白记。
-- 2. 唯一索引从「只覆盖 open」扩到「覆盖 open + ignored」：
--    原来的 partial index 只约束 open 行，于是被忽略的行在下一轮 lint
--    里**不与新的 open 行冲突**，upsert 会另起一行 open 记录 ——
--    忽略决定被当场撤销。索引扩了之后，upsert 必须改为「命中 ignored 行就
--    刷新那一行并保持 ignored」，见 repository/wiki_lint_finding.go。
--
-- 为什么索引不覆盖 resolved
-- --------------------------
-- resolved 表示「最近一轮 lint 没再检出」，它随时可能复发 —— 复发的同一条
-- 断链应该能重新变成 open，所以 resolved 不该参与唯一约束。

DO $$ BEGIN RAISE NOTICE '[Migration 000120] Adding lint-finding ignore support'; END $$;

-- ---------------------------------------------------------------------
-- note 列
-- ---------------------------------------------------------------------
ALTER TABLE wiki_lint_findings ADD COLUMN IF NOT EXISTS note TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN wiki_lint_findings.note IS
    'Why a human ignored this finding (false positive / accepted as-is). Empty when not ignored.';

-- ---------------------------------------------------------------------
-- 唯一索引扩到 open + ignored
-- ---------------------------------------------------------------------
-- 历史数据里可能同时存在一条 ignored 行和一条同指纹的 open 行
-- （ignored 从来没人设过，所以现在必然是 0 行；这里仍然做一次防御性清理：
-- 人的忽略决定优先，删掉重复的 open 行）。
DELETE FROM wiki_lint_findings open_row
USING wiki_lint_findings ignored_row
WHERE open_row.knowledge_base_id = ignored_row.knowledge_base_id
  AND open_row.fingerprint = ignored_row.fingerprint
  AND open_row.status = 'open'
  AND ignored_row.status = 'ignored';

DROP INDEX IF EXISTS idx_wiki_lint_findings_open_fingerprint;

CREATE UNIQUE INDEX IF NOT EXISTS idx_wiki_lint_findings_open_fingerprint
    ON wiki_lint_findings (knowledge_base_id, fingerprint)
    WHERE status IN ('open', 'ignored');
