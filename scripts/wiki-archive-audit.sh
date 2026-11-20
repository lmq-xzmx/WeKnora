#!/bin/sh
# Wiki 归档页生产核查（只读）
#
# 核查目标：AutoFix 的 empty_content 分支会把空内容页置为 status='archived'，
# 但归档只改 status、不动 deleted_at —— 而 slug 唯一索引是 partial 的
# （WHERE deleted_at IS NULL），所以归档页仍占着 (kb_id, slug)。
# wiki 的 slug 是内容派生的确定性标识（summary/<knowledgeID>），
# 源文档重新入库必然重建同 slug → 撞唯一约束失败。
#
# 用法（在生产机 WeKnora-postgres 容器内执行，或宿主机 docker exec）：
#   docker exec WeKnora-postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tAc "<SQL>"'
#
# 输出四行：总数 / 归档未删（缺陷实例）/ 活页 / 软删页
# 判读：archived_not_deleted > 0 → 缺陷已在该环境发生，需修 empty_content 分支。

docker exec WeKnora-postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -tA -c "
SELECT
  (SELECT count(*) FROM wiki_pages) AS total,
  (SELECT count(*) FROM wiki_pages WHERE status='"'"'archived'"'"' AND deleted_at IS NULL) AS archived_not_deleted,
  (SELECT count(*) FROM wiki_pages WHERE deleted_at IS NULL) AS live,
  (SELECT count(*) FROM wiki_pages WHERE deleted_at IS NOT NULL) AS soft_deleted,
  (SELECT count(DISTINCT knowledge_base_id) FROM wiki_pages WHERE deleted_at IS NULL) AS live_kbs;
"'
