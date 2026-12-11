import { get, post, put, del, postUpload, getDown } from "../../utils/request";
import type { KnowledgeProcessOverrides } from '@/types/knowledgeProcess';
import type { AuditLog, AuditOutcome, ListAuditLogResponse } from '@/api/tenant/audit-log';
import { buildListKnowledgeFilesQuery } from './knowledgeFileListQuery';

export { buildListKnowledgeFilesQuery } from './knowledgeFileListQuery';

export type KnowledgeBaseActivity = AuditLog;

export interface ListKnowledgeBaseActivityParams {
  after_id?: number;
  limit?: number;
  action?: string;
  outcome?: AuditOutcome;
  actor?: string;
}

export async function listKnowledgeBaseActivity(
  id: string,
  params: ListKnowledgeBaseActivityParams = {},
): Promise<ListAuditLogResponse> {
  const query = new URLSearchParams();
  if (params.after_id) query.set('after_id', String(params.after_id));
  if (params.limit) query.set('limit', String(params.limit));
  if (params.action) query.set('action', params.action);
  if (params.outcome) query.set('outcome', params.outcome);
  if (params.actor) query.set('actor', params.actor);
  const qs = query.toString();
  return (await get(`/api/v1/knowledge-bases/${id}/activity${qs ? `?${qs}` : ''}`)) as unknown as ListAuditLogResponse;
}

// 知识库管理 API（列表、创建、获取、更新、删除、复制）
export function listKnowledgeBases(params?: {
  agent_id?: string;
  agent_source_tenant_id?: string;
  /**
   * Optional creator filter. Server-side semantics:
   *   - "mine"   → only KBs whose creator_id matches the caller
   *   - "others" → only KBs created by someone else in this tenant
   *   - omitted/"all" → no filter
   * KBs predating the RBAC backfill (creator_id="") never match
   * mine/others — they fall out of both views by design.
   */
  creator?: 'all' | 'mine' | 'others';
}) {
  const query = new URLSearchParams();
  if (params?.agent_id) query.set('agent_id', params.agent_id);
  if (params?.agent_source_tenant_id) query.set('agent_source_tenant_id', params.agent_source_tenant_id);
  if (params?.creator && params.creator !== 'all') query.set('creator', params.creator);
  const qs = query.toString();
  return get(qs ? `/api/v1/knowledge-bases?${qs}` : '/api/v1/knowledge-bases');
}

// Read-only vector-store binding metadata enriched onto every KB
// response (list, create, get, update, pin). Source carries where the
// binding points; status reports whether that target is currently
// reachable by the server.
//
//   - source 'env'    → KB uses the tenant's env-configured store
//                       (RETRIEVE_DRIVER). vector_store_id is null and
//                       vector_store_name is the localized "System
//                       default" label; vector_store_engine_type still
//                       reports the underlying engine (e.g. "postgres").
//   - source 'user'   → KB is bound to a tenant-owned VectorStore.
//                       vector_store_id / name / engine_type are real.
//   - source 'shared' → KB belongs to a different tenant and is
//                       readable via cross-organization sharing. The
//                       server strips vector_store_id and engine_type
//                       to avoid leaking the owner tenant's store
//                       inventory; only this source marker arrives.
//   - status 'unavailable' → the binding cannot be reached right now
//                       (deleted row, registry miss, transient infra
//                       failure). Operators recover via the global
//                       Vector Stores settings page.
export type VectorStoreSource = 'env' | 'user' | 'shared' | 'unavailable';
export type VectorStoreStatus = 'available' | 'unavailable';

export interface KnowledgeBaseStoreView {
  vector_store_id?: string | null;
  vector_store_name?: string;
  vector_store_engine_type?: string;
  vector_store_source?: VectorStoreSource;
  vector_store_status?: VectorStoreStatus;
}

export function createKnowledgeBase(data: {
  name: string;
  description?: string;
  type?: 'document' | 'faq';
  chunking_config?: any;
  embedding_model_id?: string;
  summary_model_id?: string;
  auto_tag_config?: { enabled: boolean; model_id?: string; max_tags?: number; skip_if_tagged?: boolean };
  // Opt-in binding to a specific tenant-owned VectorStore. Omit (or
  // send undefined / empty string) to fall back to the env-configured
  // store. Immutable after creation — UpdateKnowledgeBase intentionally
  // does not accept this field.
  vector_store_id?: string;
  // Concrete tenant-owned storage instance. When omitted, the tenant default
  // backend is bound by the server at creation time.
  storage_backend_id?: string;
  vlm_config?: {
    enabled: boolean;
    model_id?: string;
    description_language?: string;
    custom_instructions?: string;
  };
  storage_provider_config?: { provider: string };
  storage_config?: any; // legacy, kept for backward compat (dual-write)
  asr_config?: {
    enabled: boolean;
    model_id?: string;
    language?: string;
  };
  extract_config?: any;
  faq_config?: { index_mode: string; question_index_mode?: string };
  wiki_config?: {
    synthesis_model_id?: string;
    max_pages_per_ingest?: number;
    extraction_granularity?: 'focused' | 'standard' | 'exhaustive';
    content_instructions?: string;
    extraction_instructions?: string;
    /**
     * Hold freshly generated pages in 'draft' until a human publishes them.
     * Off by default — existing knowledge bases keep auto-publishing.
     */
    require_review?: boolean;
    /**
     * Annotation switches. Absent means "not configured", which the
     * backend fills in with its defaults.
     */
    doc_note_config?: DocNoteConfig;
  };
  indexing_strategy?: {
    vector_enabled: boolean;
    keyword_enabled: boolean;
    wiki_enabled: boolean;
    graph_enabled: boolean;
  };
}) {
  return post(`/api/v1/knowledge-bases`, data);
}

/**
 * 批注功能的开关集合。
 *
 * 每一个开关都对应链路上的一环，可以按知识库的用途单独打开或关闭。
 * 后端对未配置的字段会填默认值，所以前端不需要给全。
 */
export interface DocNoteConfig {
  /** 总开关。关闭后不显示批注入口，也拒绝写入。 */
  enabled?: boolean;
  /** 只读成员是否可以写批注。 */
  allow_viewer_write?: boolean;
  /** 允许创建的批注种类。留空表示全部允许。 */
  allowed_kinds?: DocNoteKind[];
  /** 每人每分钟写批注上限。0 表示用后端默认值。 */
  rate_limit_per_minute?: number;

  /** 转正总开关：把批注变成知识库里的源文档。 */
  promote_enabled?: boolean;
  /** 转正是否要求对知识库有写权限。 */
  promote_require_write?: boolean;
  /** 允许转正的批注种类。留空表示「纠错」和「补充事实」。 */
  promote_allowed_kinds?: DocNoteKind[];
  /** 转正的落点：knowledge（进知识库本体）/ wiki_page（定向挂到那一页）。 */
  promote_targets?: ('knowledge' | 'wiki_page')[];
  /**
   * 转正时把修订写回原文（被批注的那篇文档），
   * 原文保留，下面挂一条带日期和署名的修订行。
   */
  promote_revise_source?: boolean;
  /** 转正后是否成为一等源文档（可检索、影响问答）。 */
  promote_as_first_class_source?: boolean;
  /** 转正后是否定向挂到被批注的那一页。 */
  promote_direct_to_page?: boolean;
  /** 转正后是否自动把该页标记为待重编译。 */
  auto_recompile?: boolean;
  /** 每人每分钟转正上限。 */
  promote_rate_limit_per_minute?: number;

  /** 是否把转正内容注入 wiki 编译。 */
  injection_enabled?: boolean;
  /** 注入通道：addition（作为源材料）/ instructions（作为该页指令）/ 两者。 */
  injection_channel?: 'addition' | 'instructions' | 'addition+instructions';
  /** 每页最多注入多少条。 */
  injection_max_per_page?: number;
  /** 注入时是否带上被批注的原文。 */
  injection_include_quote?: boolean;
  /** 注入导致的改写是否必须经过审批。 */
  injection_require_review?: boolean;

  /** 正文被改写后是否自动重挂载批注锚点。 */
  reanchor_enabled?: boolean;
  /** 重挂载的相似度阈值。 */
  reanchor_similarity?: number;
  /** 改写后是否自动关闭批注。 */
  auto_resolve_on_rewrite?: boolean;

  /** 是否显示批注待办面板。 */
  panel_enabled?: boolean;
  /** 待办面板范围：page（当前页）/ knowledge_base（整库）。 */
  panel_scope?: 'page' | 'knowledge_base';

  /** 是否生成知识缺口报告。 */
  gap_report_enabled?: boolean;
  /** 多少条批注指向同一处才算一个缺口。 */
  gap_report_threshold?: number;
}

/** 批注种类。 */
export type DocNoteKind = 'comment' | 'correction' | 'fact' | 'question';

/**
 * 批注开关的默认值。
 *
 * 必须始终随配置一起提交：后端把 wiki_config 当成一个整体 JSON 存，
 * 少传一个字段就等于把它关掉。空对象会让「启用批注」变成 false，
 * 于是保存一次知识库设置就把批注悄悄关了。
 */
export const DEFAULT_DOC_NOTE_CONFIG: Required<DocNoteConfig> = {
  enabled: true,
  allow_viewer_write: true,
  allowed_kinds: ['comment', 'correction', 'fact', 'question'],
  rate_limit_per_minute: 30,

  promote_enabled: false,
  promote_require_write: true,
  promote_allowed_kinds: ['correction', 'fact'],
  promote_targets: ['wiki_page'],
  promote_revise_source: false,
  promote_as_first_class_source: false,
  promote_direct_to_page: true,
  auto_recompile: false,
  promote_rate_limit_per_minute: 10,

  injection_enabled: false,
  injection_channel: 'addition+instructions',
  injection_max_per_page: 5,
  injection_include_quote: true,
  injection_require_review: false,

  reanchor_enabled: true,
  reanchor_similarity: 0.8,
  auto_resolve_on_rewrite: false,

  panel_enabled: true,
  panel_scope: 'page',

  gap_report_enabled: false,
  gap_report_threshold: 3,
};

export function getKnowledgeBaseById(id: string, options?: { agent_id?: string; agent_source_tenant_id?: string }) {
  const query = new URLSearchParams();
  if (options?.agent_id) query.set('agent_id', options.agent_id);
  if (options?.agent_source_tenant_id) query.set('agent_source_tenant_id', options.agent_source_tenant_id);
  const qs = query.toString();
  return get(qs ? `/api/v1/knowledge-bases/${id}?${qs}` : `/api/v1/knowledge-bases/${id}`);
}

export function updateKnowledgeBase(id: string, data: {
  name: string;
  description?: string;
  config?: {
    chunking_config?: any;
    image_processing_config?: any;
    faq_config?: any;
    wiki_config?: {
      synthesis_model_id?: string;
      max_pages_per_ingest?: number;
      extraction_granularity?: 'focused' | 'standard' | 'exhaustive';
      content_instructions?: string;
      extraction_instructions?: string;
      /** Hold freshly generated pages in 'draft' until a human publishes them. */
      require_review?: boolean;
      /** Annotation switches. */
      doc_note_config?: DocNoteConfig;
    };
    auto_tag_config?: { enabled: boolean; model_id?: string; max_tags?: number; skip_if_tagged?: boolean };
    profile_config?: KnowledgeBaseProfileConfig;
    /** Answer-stage instructions: what the model must do when it answers from this KB. */
    answer_config?: KnowledgeBaseAnswerConfig;
    indexing_strategy?: {
      vector_enabled: boolean;
      keyword_enabled: boolean;
      wiki_enabled: boolean;
      graph_enabled: boolean;
    };
  }
}) {
  return put(`/api/v1/knowledge-bases/${id}`, data);
}

/** Opt-in automatic generation of the knowledge-base description. */
export interface KnowledgeBaseProfileConfig {
  enabled: boolean;
  model_id?: string;
  custom_instructions?: string;
}

/** Answer-stage instructions of a knowledge base. */
export interface KnowledgeBaseAnswerConfig {
  instructions?: string;
}

export interface KnowledgeBaseProfileNamedCount {
  name: string;
  count: number;
}

/**
 * Machine-generated knowledge-base description. Derived from per-document
 * profiles; never overwrites the user-authored description.
 */
export interface KnowledgeBaseProfile {
  gist?: string;
  topics?: string[];
  typical_questions?: string[];
  stats?: {
    document_count: number;
    profiled_count: number;
    file_types?: KnowledgeBaseProfileNamedCount[];
    tags?: KnowledgeBaseProfileNamedCount[];
    raw_topics?: KnowledgeBaseProfileNamedCount[];
    doc_types?: KnowledgeBaseProfileNamedCount[];
    folders?: string[];
    earliest_at?: string;
    latest_at?: string;
  };
  aggregate_hash?: string;
  status?: 'ready' | 'empty' | 'failed' | string;
  error?: string;
  model_id?: string;
  generated_at?: string;
}

/** Regenerates the AI description of a knowledge base synchronously. */
export function generateKnowledgeBaseProfile(id: string) {
  return post(`/api/v1/knowledge-bases/${id}/profile/generate`, {});
}

export function rebuildKBIndex(kbId: string) {
  return post(`/api/v1/knowledge-bases/${kbId}/rebuild-index`, {});
}

export function deleteKnowledgeBase(id: string) {
  return del(`/api/v1/knowledge-bases/${id}`);
}

export function copyKnowledgeBase(data: { source_id: string; target_id?: string }) {
  return post(`/api/v1/knowledge-bases/copy`, data);
}

export function duplicateKnowledgeBase(id: string) {
  return post(`/api/v1/knowledge-bases/${id}/duplicate`);
}

// 获取可移动目标知识库列表（同类型、同Embedding模型）
export function listMoveTargets(sourceKbId: string) {
  return get(`/api/v1/knowledge-bases/${sourceKbId}/move-targets`);
}

// 移动知识到其他知识库
export function moveKnowledge(data: {
  knowledge_ids: string[];
  source_kb_id: string;
  target_kb_id: string;
  mode: 'reuse_vectors' | 'reparse';
}) {
  return post('/api/v1/knowledge/move', data);
}

// 获取知识移动进度
export function getKnowledgeMoveProgress(taskId: string) {
  return get(`/api/v1/knowledge/move/progress/${taskId}`);
}

export function togglePinKnowledgeBase(id: string) {
  return put(`/api/v1/knowledge-bases/${id}/pin`);
}

// 知识文件 API（基于具体知识库）
// data.tag_ids: 可选，指定知识所属的多个标签 ID
export function uploadKnowledgeFile(
  kbId: string,
  data: {
    file: File
    tag_ids?: string[]
    fileName?: string
    process_config?: KnowledgeProcessOverrides | string
    [key: string]: any
  } = { file: new File([], '') },
  onProgress?: (progressEvent: any) => void,
  config?: { signal?: AbortSignal },
) {
  const formData = new FormData();
  Object.keys(data).forEach(key => {
    const value = data[key];
    if (value === undefined) return;
    if (key === 'tag_ids' && Array.isArray(value)) {
      formData.append(key, value.join(','));
    } else if (key === 'process_config' && value && typeof value !== 'string') {
      formData.append(key, JSON.stringify(value));
    } else {
      formData.append(key, value);
    }
  });
  return postUpload(`/api/v1/knowledge-bases/${kbId}/knowledge/file`, formData, onProgress, config);
}

// 从URL创建知识
// data.tag_ids: 可选，指定知识所属的多个标签 ID
export function createKnowledgeFromURL(
  kbId: string,
  data: { url: string; enable_multimodel?: boolean; tag_ids?: string[]; process_config?: KnowledgeProcessOverrides },
) {
  return post(`/api/v1/knowledge-bases/${kbId}/knowledge/url`, data);
}

// 手工创建知识
// data.tag_ids: 可选，指定知识所属的标签 ID
export function createManualKnowledge(
  kbId: string,
  data: {
    title: string
    content: string
    status: string
    tag_ids?: string[]
    process_config?: KnowledgeProcessOverrides
  },
) {
  return post(`/api/v1/knowledge-bases/${kbId}/knowledge/manual`, data);
}

export type KnowledgeListSortField = 'updated_at' | 'created_at' | 'file_name';
export type KnowledgeListSortOrder = 'asc' | 'desc';

export interface ListKnowledgeFilesParams {
  page: number;
  page_size: number;
  tag_ids?: string;
  keyword?: string;
  file_type?: string;
  parse_status?: string;
  source?: string;
  start_time?: string;
  end_time?: string;
  sort_by?: KnowledgeListSortField;
  sort_order?: KnowledgeListSortOrder;
  /**
   * 当前浏览的目录。空字符串表示知识库根目录；未定义时不按目录筛选。
   */
  folder_path?: string;
  /** 是否同时包含 folder_path 下所有子目录中的文档。 */
  folder_recursive?: boolean;
}

export function listKnowledgeFiles(kbId: string, params: ListKnowledgeFilesParams) {
  return get(`/api/v1/knowledge-bases/${kbId}/knowledge?${buildListKnowledgeFilesQuery(params)}`);
}

/** One node of the knowledge base folder tree. */
export interface KnowledgeFolderNode {
  /** Canonical folder path, e.g. "docs/spec". */
  path: string;
  /** Last segment of the path, used as the row label. */
  name: string;
  /** Documents stored directly in this folder. */
  document_count: number;
  /** Documents in this folder plus every descendant folder. */
  total_count: number;
  children?: KnowledgeFolderNode[];
}

export interface KnowledgeFolderTree {
  /** Documents that are not part of any uploaded folder. */
  root_document_count: number;
  /** Documents in the whole knowledge base. */
  total_document_count: number;
  folders: KnowledgeFolderNode[];
}

export function listKnowledgeFolders(kbId: string) {
  return get(`/api/v1/knowledge-bases/${kbId}/knowledge/folders`);
}

/**
 * Re-file documents under `folderPath` ('' = knowledge base top level). Folders
 * are derived from the stored paths, so a path that does not exist yet is
 * created by this call. Only the grouping changes; documents are not re-parsed.
 */
export function moveKnowledgeToFolder(kbId: string, ids: string[], folderPath: string) {
  return post('/api/v1/knowledge/folder', {
    kb_id: kbId,
    knowledge_ids: ids,
    folder_path: folderPath,
  });
}

/** Rename or move a folder together with everything below it. */
export function renameKnowledgeFolder(kbId: string, from: string, to: string) {
  return put(`/api/v1/knowledge-bases/${kbId}/knowledge/folders`, { from, to });
}

export function getKnowledgeDetails(id: string, options?: { agent_id?: string; agent_source_tenant_id?: string }) {
  const query = new URLSearchParams();
  if (options?.agent_id) query.set('agent_id', options.agent_id);
  if (options?.agent_source_tenant_id) query.set('agent_source_tenant_id', options.agent_source_tenant_id);
  const qs = query.toString();
  return get(qs ? `/api/v1/knowledge/${id}?${qs}` : `/api/v1/knowledge/${id}`);
}

export function updateManualKnowledge(
  id: string,
  data: { title: string; content: string; status: string; process_config?: KnowledgeProcessOverrides },
) {
  return put(`/api/v1/knowledge/manual/${id}`, data);
}

export function reparseKnowledge(id: string, data?: { process_config?: KnowledgeProcessOverrides }) {
  return post(`/api/v1/knowledge/${id}/reparse`, data);
}

export function cancelKnowledgeParse(id: string) {
  return post(`/api/v1/knowledge/${id}/cancel-parse`);
}

export function getKnowledgeSpans(id: string, attempt?: number) {
  const qs = attempt ? `?attempt=${attempt}` : '';
  return get(`/api/v1/knowledge/${id}/spans${qs}`);
}

export function delKnowledgeDetails(id: string) {
  return del(`/api/v1/knowledge/${id}`);
}

// 批量删除（同一知识库内）。后端会校验所有 id 隶属于 kb_id 且具有编辑权限。
export function batchDeleteKnowledge(kbId: string, ids: string[]) {
  return post(`/api/v1/knowledge/batch-delete`, { kb_id: kbId, ids });
}

export function downKnowledgeDetails(id: string) {
  return getDown(`/api/v1/knowledge/${id}/download`);
}

// 使用已有登录和租户请求头下载 ZIP，不将凭据放入下载链接。
export function batchDownloadKnowledge(kbId: string, ids: string[], signal?: AbortSignal): Promise<Blob> {
  return post<Blob>(`/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/knowledge/batch-download`, { ids }, {
    responseType: 'blob',
    timeout: 300000,
    signal,
  });
}

export function previewKnowledgeFile(id: string) {
  return getDown(`/api/v1/knowledge/${id}/preview`);
}

/** @param idsQueryString - query string with ids (e.g. ids=xxx&ids=yyy) */
export function batchQueryKnowledge(idsQueryString: string, kbId?: string, agentId?: string, agentSourceTenantId?: string) {
  let qs = idsQueryString;
  if (kbId) qs += `&kb_id=${encodeURIComponent(kbId)}`;
  if (agentId) qs += `&agent_id=${encodeURIComponent(agentId)}`;
  if (agentSourceTenantId) qs += `&agent_source_tenant_id=${encodeURIComponent(agentSourceTenantId)}`;
  return get(`/api/v1/knowledge/batch?${qs}`);
}

export const KNOWLEDGE_CHUNK_PAGE_SIZE = 25;

export function getKnowledgeDetailsCon(id: string, page: number) {
  return get(`/api/v1/chunks/${id}?page=${page}&page_size=${KNOWLEDGE_CHUNK_PAGE_SIZE}`);
}

export interface ChunkEditPayload {
  content?: string;
  is_enabled?: boolean;
  expected_revision?: number;
}

export function updateDocumentChunk(knowledgeId: string, chunkId: string, data: ChunkEditPayload) {
  return put(`/api/v1/chunks/${knowledgeId}/${chunkId}`, data);
}

export function listChunkRevisions(knowledgeId: string, chunkId: string) {
  return get(`/api/v1/chunks/${knowledgeId}/${chunkId}/revisions`);
}

export function revertDocumentChunk(knowledgeId: string, chunkId: string, revision: number, expectedRevision: number) {
  return post(`/api/v1/chunks/${knowledgeId}/${chunkId}/revert`, {
    revision,
    expected_revision: expectedRevision,
  });
}

export function updateKnowledgeMetadata(knowledgeId: string, customMetadata: Record<string, unknown>) {
  return put(`/api/v1/knowledge/${knowledgeId}`, { custom_metadata: customMetadata });
}

export function updateKnowledgeSummary(knowledgeId: string, description: string) {
  return put(`/api/v1/knowledge/${knowledgeId}`, { description });
}

export function regenerateKnowledgeSummary(knowledgeId: string) {
  return post(`/api/v1/knowledge/${knowledgeId}/regenerate-summary`, {});
}

// Get chunk by chunk_id only (new endpoint - to be added to backend)
export function getChunkByIdOnly(chunkId: string) {
  return get(`/api/v1/chunks/by-id/${chunkId}`);
}

// Delete a single generated question from a chunk by question ID
export function deleteGeneratedQuestion(chunkId: string, questionId: string) {
  return del(`/api/v1/chunks/by-id/${chunkId}/questions`, { question_id: questionId });
}

export function upsertGeneratedQuestion(chunkId: string, question: string, questionId?: string) {
  return put(`/api/v1/chunks/by-id/${chunkId}/questions`, {
    question_id: questionId || '',
    question,
  });
}

export function regenerateGeneratedQuestions(chunkId: string) {
  return post(`/api/v1/chunks/by-id/${chunkId}/questions/regenerate`, {});
}

export function listKnowledgeTags(
  kbId: string,
  params?: { page?: number; page_size?: number; keyword?: string },
) {
  const query = buildQuery(params);
  return get(`/api/v1/knowledge-bases/${kbId}/tags${query}`);
}

export function createKnowledgeBaseTag(
  kbId: string,
  data: { name: string; color?: string; sort_order?: number },
) {
  return post(`/api/v1/knowledge-bases/${kbId}/tags`, data);
}

export function updateKnowledgeBaseTag(
  kbId: string,
  tagId: string,
  data: { name?: string; color?: string; sort_order?: number },
) {
  return put(`/api/v1/knowledge-bases/${kbId}/tags/${tagId}`, data);
}

export function deleteKnowledgeBaseTag(kbId: string, tagSeqId: number, params?: { force?: boolean }) {
  const forceQuery = params?.force ? '?force=true' : '';
  return del(`/api/v1/knowledge-bases/${kbId}/tags/${tagSeqId}${forceQuery}`);
}

export function updateKnowledgeTagBatch(data: { updates: Record<string, string[]> }) {
  return put(`/api/v1/knowledge/tags`, data);
}

export function updateFAQEntryTagBatch(kbId: string, data: { updates: Record<number, number | null> }) {
  return put(`/api/v1/knowledge-bases/${kbId}/faq/entries/tags`, data);
}

const buildQuery = (params?: Record<string, any>) => {
  if (!params) return '';
  const query = new URLSearchParams();
  Object.entries(params).forEach(([key, value]) => {
    if (value === undefined || value === null || value === '') return;
    query.append(key, String(value));
  });
  const queryString = query.toString();
  return queryString ? `?${queryString}` : '';
};

export function listFAQEntries(
  kbId: string,
  params?: {
    page?: number
    page_size?: number
    tag_id?: number
    tag_ids?: string
    keyword?: string
    is_enabled?: boolean
  },
) {
  const query = buildQuery(params);
  return get(`/api/v1/knowledge-bases/${kbId}/faq/entries${query}`);
}

export function upsertFAQEntries(kbId: string, data: { entries: any[]; mode: 'append' | 'replace' }) {
  return post(`/api/v1/knowledge-bases/${kbId}/faq/entries`, data);
}

export function createFAQEntry(kbId: string, data: any) {
  return post(`/api/v1/knowledge-bases/${kbId}/faq/entry`, data);
}

export function updateFAQEntry(kbId: string, entryId: number, data: any) {
  return put(`/api/v1/knowledge-bases/${kbId}/faq/entries/${entryId}`, data);
}

// Unified batch update API - supports is_enabled, is_recommended, tag_id
// Supports two modes:
// 1. By entry ID: use by_id field
// 2. By Tag: use by_tag field to apply the same update to all entries under a tag
export interface FAQEntryFieldsUpdate {
  is_enabled?: boolean
  is_recommended?: boolean
  tag_id?: number | null
}

export interface FAQEntryFieldsBatchRequest {
  by_id?: Record<number, FAQEntryFieldsUpdate>
  by_tag?: Record<number, FAQEntryFieldsUpdate>
  exclude_ids?: number[]
}

export function updateFAQEntryFieldsBatch(kbId: string, data: FAQEntryFieldsBatchRequest) {
  return put(`/api/v1/knowledge-bases/${kbId}/faq/entries/fields`, data);
}

export function deleteFAQEntries(kbId: string, ids: number[]) {
  return del(`/api/v1/knowledge-bases/${kbId}/faq/entries`, { ids });
}

export function searchFAQEntries(
  kbId: string,
  data: {
    query_text: string
    vector_threshold?: number
    match_count?: number
  }
) {
  return post(`/api/v1/knowledge-bases/${kbId}/faq/search`, data);
}

// Export FAQ entries as CSV or JSON file
export async function exportFAQEntries(kbId: string, format: 'csv' | 'json' = 'csv'): Promise<Blob> {
  const suffix = format === 'json' ? '?format=json' : ''
  const response = await getDown(`/api/v1/knowledge-bases/${kbId}/faq/entries/export${suffix}`)
  return response as unknown as Blob
}

// FAQ Import Progress API
export interface FAQBlockedEntry {
  index: number
  standard_question: string
  reason: string
}

export interface FAQSuccessEntry {
  index: number
  seq_id: number
  tag_id?: number
  tag_name?: string
  standard_question: string
}

export interface FAQImportProgress {
  task_id: string
  kb_id: string
  knowledge_id: string
  status: 'pending' | 'processing' | 'completed' | 'failed'
  progress: number
  total: number
  processed: number
  blocked: number
  blocked_entries?: FAQBlockedEntry[]
  success_entries?: FAQSuccessEntry[]
  message: string
  error: string
  created_at: number
  updated_at: number
}

export function getFAQImportProgress(taskId: string) {
  return get(`/api/v1/faq/import/progress/${taskId}`);
}

export function updateFAQImportResultDisplayStatus(knowledgeBaseId: string, displayStatus: 'open' | 'close') {
  return put(`/api/v1/knowledge-bases/${knowledgeBaseId}/faq/import/last-result/display`, {
    display_status: displayStatus
  });
}

export function searchKnowledge(
  keyword: string,
  offset = 0,
  limit = 20,
  fileTypes?: string[],
  options?: { agent_id?: string; agent_source_tenant_id?: string; recent?: boolean }
) {
  const query = new URLSearchParams();
  if (keyword) {
    query.set('keyword', keyword);
  }
  query.set('offset', String(offset));
  query.set('limit', String(limit));
  if (fileTypes && fileTypes.length > 0) {
    query.set('file_types', fileTypes.join(','));
  }
  if (options?.agent_id) query.set('agent_id', options.agent_id);
  if (options?.agent_source_tenant_id) query.set('agent_source_tenant_id', options.agent_source_tenant_id);
  if (options?.recent) query.set('recent', 'true');
  return get(`/api/v1/knowledge/search?${query.toString()}`);
}

export function knowledgeSemanticSearch(data: {
  query: string;
  knowledge_base_ids?: string[];
  knowledge_ids?: string[];
}) {
  return post('/api/v1/knowledge-search', data);
}

export function batchReparseKnowledge(kbId: string, ids: string[], processConfig?: KnowledgeProcessOverrides) {
  return post(`/api/v1/knowledge/batch-reparse`, {
    kb_id: kbId,
    ids,
    process_config: processConfig,
  });
}


// ---------------------------------------------------------------------------
// Wiki lint findings ledger (P1-2b) + human publication gate (P1-5)
// ---------------------------------------------------------------------------

export type WikiLintIssueType =
  | 'orphan_page'
  | 'broken_link'
  | 'stale_ref'
  | 'missing_cross_ref'
  | 'empty_content';

export interface WikiLintFinding {
  id: string;
  knowledge_base_id: string;
  page_id: string;
  slug: string;
  target_slug: string;
  issue_type: WikiLintIssueType;
  severity: 'error' | 'warning' | 'info';
  status: 'open' | 'resolved' | 'ignored';
  description: string;
  /** 忽略理由（误报 / 有意为之）。只在 ignored 时有值。 */
  note?: string;
  auto_fixable: boolean;
  fingerprint: string;
  first_seen_at: string;
  last_seen_at: string;
}

export interface WikiLintFindingList {
  items: WikiLintFinding[];
  total: number;
}

export interface WikiLintFindingSummary {
  knowledge_base_id: string;
  total: number;
  by_type: Record<string, number>;
  by_severity: Record<string, number>;
}

export function listWikiLintFindings(
  kbId: string,
  params?: { issue_type?: string; status?: string; limit?: number },
) {
  const query = new URLSearchParams();
  if (params?.issue_type) query.set('issue_type', params.issue_type);
  if (params?.status) query.set('status', params.status);
  if (params?.limit) query.set('limit', String(params.limit));
  const qs = query.toString();
  return get(
    `/api/v1/knowledgebase/${kbId}/wiki/findings${qs ? `?${qs}` : ''}`,
  ) as Promise<WikiLintFindingList>;
}

export function getWikiLintFindingSummary(kbId: string) {
  return get(
    `/api/v1/knowledgebase/${kbId}/wiki/findings/summary`,
  ) as Promise<WikiLintFindingSummary>;
}

/** Run a lint pass. depth=deep adds the O(NxM) cross-reference check (slow). */
export function runWikiLint(kbId: string, depth?: 'shallow' | 'deep') {
  const qs = depth ? `?depth=${depth}` : '';
  return get(`/api/v1/knowledgebase/${kbId}/wiki/lint${qs}`);
}

/**
 * Publish one draft page.
 *
 * The slug goes in the query, not the path: wiki slugs contain slashes
 * ("summary/<id>") and the API cannot express that as a path segment.
 */
export function publishWikiPage(kbId: string, slug: string) {
  return post(
    `/api/v1/knowledgebase/${kbId}/wiki/publish?slug=${encodeURIComponent(slug)}`,
  );
}

/** Publish every draft page of the knowledge base. */
export function publishAllWikiDraftPages(kbId: string) {
  return post(`/api/v1/knowledgebase/${kbId}/wiki/publish-all`);
}

// ---------------------------------------------------------------------------
// Trust marks (P2-1 / P2-2 / P2-3)
// ---------------------------------------------------------------------------

export interface WikiStalePage {
  slug: string;
  title: string;
  page_type: string;
  status: string;
  stale?: boolean;
  contested?: boolean;
  /**
   * 为什么过期：manual（人工标记）/ source_updated（源文档变了）/
   * recompile_pending（已排队重编译，但页面还没被重新生成）。
   * recompile_pending 且重编译跑完之后仍然是它 = 源文档已经不再产出这一页。
   */
  stale_reason?: string;
}

/**
 * Pages whose source document changed but which were not regenerated.
 *
 * A stale page is still readable — it is simply not guaranteed to match
 * its source any more, so the browse surface labels it.
 */
export function listStaleWikiPages(kbId: string, limit?: number) {
  const qs = limit ? `?limit=${limit}` : '';
  return get(
    `/api/v1/knowledgebase/${kbId}/wiki/stale${qs}`,
  ) as Promise<WikiStalePage[]>;
}

/** Mark a page as possibly out of date, or clear the mark. */
export function setWikiPageStale(kbId: string, slug: string, stale: boolean) {
  return post(`/api/v1/knowledgebase/${kbId}/wiki/stale`, { slug, stale });
}

export interface WikiConflictEntry {
  issue_id: string;
  page_id: string;
  slug: string;
  issue_type: string;
  description: string;
  status: 'pending' | 'resolved' | 'ignored';
  authority_priority: number;
  authority_note: string;
  reported_by: string;
  suspected_knowledge_ids?: string[];
  created_at: string;
  updated_at: string;
  /** 同页还没处理的结构性发现数（lint 台账，按 kb_id+page_id 关联）。 */
  open_findings: number;
  finding_types?: string[];
}

export interface WikiConflictList {
  items: WikiConflictEntry[];
  total: number;
}

/** 冲突登记簿：语义分歧 + 同页未裁决的结构性发现。 */
export function listWikiConflicts(
  kbId: string,
  params?: { status?: string; limit?: number },
) {
  const query = new URLSearchParams();
  if (params?.status) query.set('status', params.status);
  if (params?.limit) query.set('limit', String(params.limit));
  const qs = query.toString();
  return get(
    `/api/v1/knowledgebase/${kbId}/wiki/conflicts${qs ? `?${qs}` : ''}`,
  ) as Promise<WikiConflictList>;
}

/**
 * 把一条 lint 发现标为「忽略」（误报 / 有意为之），或把它恢复为待处理。
 *
 * 忽略过的发现不会再被 P1-3 回灌进 ingest 提示词 —— 这是让自维护闭环
 * 不吃自己噪声的出口。
 */
export function updateWikiFindingStatus(
  kbId: string,
  fingerprint: string,
  payload: { status: 'ignored' | 'open'; note?: string },
) {
  return put(
    `/api/v1/knowledgebase/${kbId}/wiki/findings/${fingerprint}/status`,
    payload,
  );
}

export interface WikiPendingPageVersion {
  id: string;
  knowledge_base_id: string;
  page_id: string;
  slug: string;
  /** 生成这一版时的线上版本号。 */
  base_version: number;
  title: string;
  content: string;
  summary: string;
  page_type: string;
  note?: string;
  status: 'pending' | 'approved' | 'rejected';
  created_at: string;
  updated_at: string;
}

/** 待发布版本：管线生成了新内容，但等人批准后才替换线上内容。 */
export function listWikiPendingVersions(kbId: string, limit = 50) {
  return get(
    `/api/v1/knowledgebase/${kbId}/wiki/pending?limit=${limit}`,
  ) as Promise<WikiPendingPageVersion[]>;
}

/** 批准一个待发布版本：新内容上位，旧内容进历史快照。 */
export function approveWikiPendingVersion(kbId: string, id: string) {
  return post(`/api/v1/knowledgebase/${kbId}/wiki/pending/${id}/approve`, {});
}

/** 驳回一个待发布版本：线上内容不动。 */
export function rejectWikiPendingVersion(kbId: string, id: string) {
  return post(`/api/v1/knowledgebase/${kbId}/wiki/pending/${id}/reject`, {});
}

export interface WikiRecompileResult {
  /** 挑出的过期页数 */
  pages: number;
  /** 实际重新排队的源文档数（多页可能引用同一篇文档） */
  documents: number;
  /** 重新排队的源文档 id */
  knowledge_ids: string[];
  /** 没有可用源引用的页数（无法自动重编译，留在过期状态等人处理） */
  skipped: number;
}

/**
 * 重新编译过期页：把它们的源文档重新投进 wiki 入库。
 *
 * 人工触发 —— 这条路要花 LLM 调用，不能由机器自动跑。
 */
export function recompileStaleWikiPages(kbId: string, limit = 100) {
  return post(
    `/api/v1/knowledgebase/${kbId}/wiki/stale/recompile?limit=${limit}`,
    {},
  ) as Promise<WikiRecompileResult>;
}

/**
 * Close a conflict and record why one side won.
 *
 * `authority_priority` ranks the conflict (higher is adjudicated first);
 * `authority_note` records the rationale.
 */
export function adjudicateWikiIssue(
  kbId: string,
  issueId: string,
  payload: {
    status: 'pending' | 'ignored' | 'resolved';
    authority_priority?: number;
    authority_note?: string;
  },
) {
  return put(
    `/api/v1/knowledgebase/${kbId}/wiki/issues/${issueId}/status`,
    payload,
  );
}
