-- doc_notes：加「种类 / 状态机 / 转正结果 / 锚点快照」四组字段。
--
-- 背景：批注原本只有「内容 + 锚点」，是纯讨论数据。要让它能改变系统输出，
-- 需要能区分它说了什么（kind）、现在处在流程的哪一步（status）、它变成了
-- 什么（promoted_*）、以及它原来指着哪段话（anchor_text，锚点哈希无法反推）。
--
-- 全部字段都有默认值或可空，老数据直接兼容，不需要回填。

ALTER TABLE doc_notes
    ADD COLUMN IF NOT EXISTS kind varchar(16) NOT NULL DEFAULT 'comment',
    ADD COLUMN IF NOT EXISTS status varchar(16) NOT NULL DEFAULT 'open',
    ADD COLUMN IF NOT EXISTS anchor_text text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS promoted_knowledge_id varchar(36) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS promoted_target_slug varchar(255) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS reanchored_from varchar(64) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS resolved_by varchar(64) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS resolved_at timestamptz;

-- 待办面板按「知识库 + 状态」查，这是它的主查询路径。
CREATE INDEX IF NOT EXISTS idx_doc_notes_kb_status
    ON doc_notes (knowledge_base_id, status);

-- 「这条批注变成了哪篇文档」的反查。
CREATE INDEX IF NOT EXISTS idx_doc_notes_promoted_knowledge
    ON doc_notes (promoted_knowledge_id)
    WHERE promoted_knowledge_id <> '';

-- 按种类筛（「只处理纠错型批注」这类视图）。
CREATE INDEX IF NOT EXISTS idx_doc_notes_kind
    ON doc_notes (kind);
