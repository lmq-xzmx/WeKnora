-- doc_notes：补「修订已落到原文」的记录。
--
-- 背景：人工修订走的是「原地改原文」而不是「新增一篇文档」——
-- 新增文档会和原文并存，两份都能被检索到，矛盾时答案会自相矛盾。
-- 原地改写需要能回答两个问题：这条批注什么时候落到原文上的？
-- 落在了哪一段？这两列就是答案，也是将来升级成结构化修订表时的迁移源。

ALTER TABLE doc_notes
    ADD COLUMN IF NOT EXISTS applied_at timestamptz,
    ADD COLUMN IF NOT EXISTS applied_block_id varchar(64) NOT NULL DEFAULT '';
