<template>
  <div class="doc-note-queue">
    <!-- 概览 -->
    <div class="queue-head">
      <span class="queue-total">{{ openCount }}</span>
      <span class="queue-total-label">{{ T.openNotes }}</span>
      <div class="queue-actions">
        <t-button size="small" variant="outline" :loading="loading" @click="refresh">
          {{ T.refresh }}
        </t-button>
      </div>
    </div>

    <!-- 缺口报告 -->
    <div v-if="gaps.length" class="queue-section">
      <div class="queue-section-title">{{ T.gapsTitle }} ({{ gaps.length }})</div>
      <p class="queue-hint">{{ T.gapsHint }}</p>
      <div v-for="(gap, index) in gaps" :key="`${gap.target_type}-${gap.target_id}-${gap.block_id}-${index}`"
        class="gap-item">
        <div class="gap-item-head">
          <t-tag size="small" variant="light" theme="warning">{{ gap.count }} {{ T.people }}</t-tag>
          <span class="gap-quote">{{ gap.quote || T.noQuote }}</span>
        </div>
        <div v-for="note in gap.notes" :key="note.id" class="gap-note">
          <b>{{ note.user_name || T.anonymous }}</b>
          <span v-if="note.kind && note.kind !== 'comment'" class="gap-kind">{{ kindLabel(note.kind) }}</span>
          <p class="gap-note-content">{{ note.content }}</p>
        </div>
      </div>
    </div>

    <!-- 待办清单 -->
    <div class="queue-section">
      <div class="queue-section-title">{{ T.queueTitle }} ({{ notes.length }})</div>
      <t-radio-group v-model="statusFilter" size="small" variant="light" class="queue-filter"
        @change="refresh">
        <t-radio-button value="">{{ T.all }}</t-radio-button>
        <t-radio-button value="open">{{ T.statusOpen }}</t-radio-button>
        <t-radio-button value="stale">{{ T.statusStale }}</t-radio-button>
        <t-radio-button value="promoted">{{ T.statusPromoted }}</t-radio-button>
        <t-radio-button value="resolved">{{ T.statusResolved }}</t-radio-button>
      </t-radio-group>

      <t-loading v-if="loading" size="small" class="queue-loading" />
      <div v-else-if="!notes.length" class="queue-empty">{{ T.empty }}</div>
      <div v-else class="queue-list">
        <div v-for="note in notes" :key="note.id" class="queue-item">
          <div class="queue-item-head">
            <b>{{ note.user_name || T.anonymous }}</b>
            <span v-if="note.kind && note.kind !== 'comment'" class="gap-kind">{{ kindLabel(note.kind) }}</span>
            <t-tag v-if="note.status === 'stale'" size="small" variant="light" theme="warning">
              {{ T.statusStale }}
            </t-tag>
            <t-tag v-else-if="note.status === 'promoted'" size="small" variant="light" theme="success">
              {{ T.statusPromoted }}
            </t-tag>
            <t-tag v-else-if="note.status === 'resolved'" size="small" variant="light" theme="default">
              {{ T.statusResolved }}
            </t-tag>
            <time>{{ formatTime(note.created_at) }}</time>
          </div>
          <p v-if="note.quote" class="queue-quote">{{ note.quote }}</p>
          <p class="queue-content">{{ note.content }}</p>
          <div class="queue-item-actions">
            <t-button v-if="canPromote(note)" size="small" variant="text" :loading="promotingId === note.id"
              @click="promote(note.id)">
              {{ T.promote }}
            </t-button>
            <t-button v-if="note.status !== 'resolved'" size="small" variant="text"
              :loading="resolvingId === note.id" @click="resolve(note.id)">
              {{ T.resolve }}
            </t-button>
            <t-button v-else size="small" variant="text" @click="resolve(note.id)">
              {{ T.reopen }}
            </t-button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'

import {
  listDocNoteGaps,
  listKBNotes,
  promoteDocNote,
  updateDocNoteStatus,
  type DocNote,
  type DocNoteGap,
  type DocNoteKind,
  type DocNoteStatus,
} from '@/api/doc-notes'

/**
 * 批注待办面板。
 *
 * 批注只能「就地消费」是个问题：谁打开哪页，看到哪页的批注；散落在几十页
 * 里的批注没人知道它们存在。这个面板把整库未处理的批注聚到一处，顺带
 * 回答一个聚合之后才看得见的问题——**同一处被几个人独立指出**，那是语料
 * 的系统性缺陷，不是几个人的个人意见。
 *
 * 自带中文文案，与 WikiHealthPanel 一致，不走全局 i18n。
 */
const props = defineProps<{ knowledgeBaseId: string }>()

const T = {
  openNotes: '条未处理的批注',
  refresh: '刷新',
  queueTitle: '待处理批注',
  gapsTitle: '被多人指出的问题',
  gapsHint: '同一处被几个人独立指出，说明那里是语料的系统性缺陷，而不是个人偏好。',
  people: '人指出',
  noQuote: '（无原文摘录）',
  all: '全部',
  statusOpen: '待处理',
  statusStale: '待复核',
  statusPromoted: '已转正',
  statusResolved: '已解决',
  empty: '没有待处理的批注。',
  anonymous: '匿名',
  promote: '转正为知识',
  resolve: '标记已解决',
  reopen: '重新打开',
  promoteDone: '已转正，这条批注已进入知识库',
  promoteFailed: '转正失败',
  resolveFailed: '状态更新失败',
  loadFailed: '批注读取失败',
  kindComment: '评论',
  kindCorrection: '纠错',
  kindFact: '补充事实',
  kindQuestion: '提问',
}

const notes = ref<DocNote[]>([])
const gaps = ref<DocNoteGap[]>([])
const loading = ref(false)
const statusFilter = ref<DocNoteStatus | ''>('')
const promotingId = ref('')
const resolvingId = ref('')

/** 还没处理掉的条数 —— 概览上的那个数字。 */
const openCount = computed(
  () => notes.value.filter((n) => n.status !== 'resolved').length,
)

function kindLabel(kind: DocNoteKind): string {
  switch (kind) {
    case 'correction':
      return T.kindCorrection
    case 'fact':
      return T.kindFact
    case 'question':
      return T.kindQuestion
    default:
      return T.kindComment
  }
}

/** 这条批注能否转正。 */
function canPromote(note: DocNote): boolean {
  return note.status !== 'promoted' && note.status !== 'resolved'
}

async function refresh() {
  if (!props.knowledgeBaseId) return
  loading.value = true
  try {
    const [list, gapList] = await Promise.all([
      listKBNotes(props.knowledgeBaseId, { status: statusFilter.value || undefined, limit: 200 }),
      listDocNoteGaps(props.knowledgeBaseId).catch(() => [] as DocNoteGap[]),
    ])
    notes.value = list
    gaps.value = gapList
  } catch (e) {
    console.error('[doc-note-queue] 读取失败', e)
    MessagePlugin.error(T.loadFailed)
  } finally {
    loading.value = false
  }
}

async function promote(noteId: string) {
  promotingId.value = noteId
  try {
    await promoteDocNote(props.knowledgeBaseId, noteId)
    MessagePlugin.success(T.promoteDone)
    await refresh()
  } catch (e) {
    console.error('[doc-note-queue] 转正失败', e)
    MessagePlugin.error(T.promoteFailed)
  } finally {
    promotingId.value = ''
  }
}

async function resolve(noteId: string) {
  resolvingId.value = noteId
  try {
    const target = notes.value.find((n) => n.id === noteId)
    const next: DocNoteStatus = target?.status === 'resolved' ? 'open' : 'resolved'
    await updateDocNoteStatus(props.knowledgeBaseId, noteId, next)
    await refresh()
  } catch (e) {
    console.error('[doc-note-queue] 更新状态失败', e)
    MessagePlugin.error(T.resolveFailed)
  } finally {
    resolvingId.value = ''
  }
}

/** 相对时间。 */
function formatTime(value: string): string {
  if (!value) return ''
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return ''
  const diff = Date.now() - d.getTime()
  const min = Math.floor(diff / 60000)
  if (min < 1) return '刚刚'
  if (min < 60) return `${min} 分钟前`
  const hour = Math.floor(min / 60)
  if (hour < 24) return `${hour} 小时前`
  const day = Math.floor(hour / 24)
  if (day < 30) return `${day} 天前`
  return d.toLocaleDateString()
}

onMounted(refresh)

defineExpose({ refresh })
</script>

<style scoped>
.doc-note-queue {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.queue-head {
  display: flex;
  align-items: center;
  gap: 8px;
}

.queue-total {
  font-size: 22px;
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.queue-total-label {
  font-size: 13px;
  color: var(--td-text-color-secondary);
  margin-right: auto;
}

.queue-section {
  border: 1px solid var(--td-component-border);
  border-radius: var(--td-radius-medium);
  padding: 10px 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.queue-section-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.queue-hint {
  font-size: 12px;
  color: var(--td-text-color-placeholder);
  line-height: 1.5;
  margin: 0;
}

.queue-filter {
  justify-content: flex-start;
}

.queue-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-height: 420px;
  overflow-y: auto;
}

.queue-item {
  border-left: 3px solid var(--td-warning-color);
  padding: 6px 10px;
  background: var(--td-bg-color-secondary);
  border-radius: var(--td-radius-small);
}

.queue-item-head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: var(--td-text-color-secondary);
  flex-wrap: wrap;
}

.queue-item-head time {
  color: var(--td-text-color-placeholder);
}

.queue-quote {
  font-size: 12px;
  color: var(--td-text-color-placeholder);
  border-left: 2px solid var(--td-component-border);
  padding-left: 8px;
  margin: 4px 0;
}

.queue-content {
  font-size: 13px;
  color: var(--td-text-color-primary);
  line-height: 1.5;
  margin: 4px 0;
}

.queue-item-actions {
  display: flex;
  gap: 4px;
}

.gap-item {
  border-left: 3px solid var(--td-error-color);
  padding: 6px 10px;
  background: var(--td-bg-color-secondary);
  border-radius: var(--td-radius-small);
}

.gap-item-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}

.gap-quote {
  font-size: 12px;
  color: var(--td-text-color-secondary);
}

.gap-note {
  font-size: 12px;
  color: var(--td-text-color-secondary);
  padding: 3px 0;
}

.gap-note-content {
  margin: 2px 0 0;
  color: var(--td-text-color-primary);
  line-height: 1.5;
}

.gap-kind {
  font-size: 11px;
  padding: 1px 6px;
  border-radius: var(--td-radius-small);
  background: var(--td-brand-color-light);
  color: var(--td-brand-color);
}

.queue-empty,
.queue-loading {
  font-size: 13px;
  color: var(--td-text-color-placeholder);
  padding: 12px 0;
}
</style>
