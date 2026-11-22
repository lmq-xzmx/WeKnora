import { get, post, del } from '@/utils/request'

/**
 * 文档批注 —— 挂在「块」上的讨论。
 *
 * 一条批注锚定的是文档里的一个块（段落/列表项/标题），
 * 锚点 id 由块的正文内容算出来（见 utils/docNoteAnchor.ts），
 * 所以在中间插入一段不会让已有批注挂到别的段落上。
 */

/** 批注目标类型。 */
export type DocNoteTargetType = 'knowledge' | 'wiki_page'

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
    target_type: DocNoteTargetType
    target_id: string
    block_id: string
    quote: string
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
