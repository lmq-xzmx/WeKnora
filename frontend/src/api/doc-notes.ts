import { get, post, put, del } from '@/utils/request'
import type { DocNoteConfig } from '@/api/knowledge-base'

/**
 * 文档批注 —— 挂在「块」上的讨论。
 *
 * 一条批注锚定的是文档里的一个块（段落/列表项/标题），
 * 锚点 id 由块的正文内容算出来（见 utils/docNoteAnchor.ts），
 * 所以在中间插入一段不会让已有批注挂到别的段落上。
 */

/** 批注目标类型。 */
export type DocNoteTargetType = 'knowledge' | 'wiki_page'

/** 批注种类。 */
export type DocNoteKind = 'comment' | 'correction' | 'fact' | 'question'

/** 批注状态。 */
export type DocNoteStatus = 'open' | 'promoted' | 'resolved' | 'stale'

export interface DocNote {
  id: string
  tenant_id: number
  knowledge_base_id: string
  target_type: string
  target_id: string
  /** 锚点 id：块正文的哈希 + 同文出现序号 */
  block_id: string
  /** 被批注的原文摘录 */
  quote: string
  start_offset: number
  end_offset: number
  content: string
  /** 种类：评论 / 纠错 / 补充事实 / 提问 */
  kind: DocNoteKind
  /** 生命周期状态 */
  status: DocNoteStatus
  /** 被批注块的正文快照，用于正文改写后重新定位 */
  anchor_text: string
  /** 转正后生成的源文档 id；空表示还没转正 */
  promoted_knowledge_id: string
  /** 转正时定向到的 wiki 页 slug */
  promoted_target_slug: string
  /** 重新定位前的旧锚点 id */
  reanchored_from: string
  /** 主题批注 id；空表示这是主题本身 */
  parent_id: string
  user_id: string
  user_name: string
  created_at: string
  updated_at: string
}

/** 一条主题批注 + 它的回复。 */
export interface DocNoteThread extends DocNote {
  replies: DocNote[]
}

interface ListResponse {
  success: boolean
  data: { threads: DocNoteThread[] }
}

interface NoteResponse {
  success: boolean
  data: DocNote
}

interface QueueResponse {
  success: boolean
  data: { notes: DocNote[] }
}

interface ConfigResponse {
  success: boolean
  data: DocNoteConfig
}

/** 读取某个文档的全部批注（主题 + 回复，按讨论发生顺序）。 */
export async function listDocNotes(
  kbId: string,
  targetType: DocNoteTargetType,
  targetId: string,
): Promise<DocNoteThread[]> {
  const query = new URLSearchParams({ target_type: targetType, target_id: targetId })
  const res = await get<ListResponse>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/doc-notes?${query.toString()}`,
  )
  return res?.data?.threads ?? []
}

/** 新增一条主题批注。 */
export async function createDocNote(
  kbId: string,
  payload: {
    kind?: DocNoteKind
    target_type: DocNoteTargetType
    target_id: string
    block_id: string
    quote: string
    anchor_text?: string
    start_offset: number
    end_offset: number
    content: string
  },
): Promise<DocNote> {
  const res = await post<NoteResponse>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/doc-notes`,
    payload,
  )
  return res.data
}

/** 在一条主题批注下回复。 */
export async function replyDocNote(
  kbId: string,
  noteId: string,
  content: string,
): Promise<DocNote> {
  const res = await post<NoteResponse>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/doc-notes/${encodeURIComponent(noteId)}/replies`,
    { content },
  )
  return res.data
}

/** 删除自己写的主题批注（连同其回复）。 */
export async function deleteDocNote(kbId: string, noteId: string): Promise<void> {
  await del(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/doc-notes/${encodeURIComponent(noteId)}`,
  )
}

/** 整个知识库的批注待办清单（跨页面）。 */
export async function listKBNotes(
  kbId: string,
  params?: { status?: DocNoteStatus | ''; limit?: number },
): Promise<DocNote[]> {
  const query = new URLSearchParams()
  if (params?.status) query.set('status', params.status)
  if (params?.limit) query.set('limit', String(params.limit))
  const qs = query.toString()
  const res = await get<QueueResponse>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/doc-notes/queue${qs ? `?${qs}` : ''}`,
  )
  return res?.data?.notes ?? []
}

/** 把批注标记为已解决，或重新打开。 */
export async function updateDocNoteStatus(
  kbId: string,
  noteId: string,
  status: DocNoteStatus,
): Promise<DocNote> {
  const res = await put<NoteResponse>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/doc-notes/${encodeURIComponent(noteId)}/status`,
    { status },
  )
  return res.data
}

/**
 * 转正：把一条批注变成知识库里的源文档。
 *
 * 转正之后它不再只是讨论，而是进入正常管线：可检索、影响问答、可被编译引用。
 * 重复调用是幂等的，不会产生第二篇文档。
 */
export async function promoteDocNote(kbId: string, noteId: string): Promise<DocNote> {
  const res = await post<NoteResponse>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/doc-notes/${encodeURIComponent(noteId)}/promote`,
    {},
  )
  return res.data
}

/** 读取该知识库的批注开关，前端据此显示可用的操作。 */
export async function getDocNoteConfig(kbId: string): Promise<DocNoteConfig> {
  const res = await get<ConfigResponse>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/doc-notes/config`,
  )
  return res?.data as DocNoteConfig
}

/**
 * 一处被多人独立指出的问题。
 *
 * 一条批注是边缘情况；三个人在**同一处**各自留下批注，是语料的系统性
 * 缺陷。这个信号只有聚合之后才看得见。
 */
export interface DocNoteGap {
  target_type: string
  target_id: string
  block_id: string
  quote: string
  /** 有多少条独立批注指向这里。 */
  count: number
  /** 种类分布。 */
  kinds: Record<string, number>
  notes: DocNote[]
}

interface GapsResponse {
  success: boolean
  data: { gaps: DocNoteGap[] }
}

/** 批注缺口报告：被多人独立指出的同一处问题。 */
export async function listDocNoteGaps(
  kbId: string,
  threshold?: number,
): Promise<DocNoteGap[]> {
  const query = new URLSearchParams()
  if (threshold) query.set('threshold', String(threshold))
  const qs = query.toString()
  const res = await get<GapsResponse>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/doc-notes/gaps${qs ? `?${qs}` : ''}`,
  )
  return res?.data?.gaps ?? []
}
