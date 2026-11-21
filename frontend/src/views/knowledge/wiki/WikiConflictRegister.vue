<template>
  <div class="conflict-register">
    <div class="health-section-title">
      {{ T.title }} ({{ conflicts.length }})
      <t-radio-group v-model="statusFilter" size="small" variant="light" class="conflict-filter">
        <t-radio-button value="pending">{{ T.filterPending }}</t-radio-button>
        <t-radio-button value="resolved">{{ T.filterResolved }}</t-radio-button>
        <t-radio-button value="ignored">{{ T.filterIgnored }}</t-radio-button>
        <t-radio-button value="">{{ T.filterAll }}</t-radio-button>
      </t-radio-group>
      <t-button size="small" variant="text" :loading="loading" @click="load">
        {{ T.refresh }}
      </t-button>
    </div>

    <t-loading v-if="loading && !conflicts.length" size="small" />
    <div v-else-if="!conflicts.length" class="health-empty">{{ T.empty }}</div>

    <div v-for="c in conflicts" :key="c.issue_id" class="conflict-item">
      <div class="health-item-head">
        <t-tag size="small" variant="light" :theme="c.status === 'pending' ? 'warning' : 'success'">
          {{ typeLabel(c.issue_type) }}
        </t-tag>
        <span class="health-item-slug">{{ c.slug }}</span>
        <span class="health-item-target">{{ T.priority }} {{ c.authority_priority }}</span>
        <span v-if="c.status !== 'pending'" class="health-item-target">{{ statusLabel(c.status) }}</span>
      </div>
      <div class="health-item-desc">{{ c.description }}</div>
      <div v-if="c.authority_note" class="health-item-desc">{{ T.note }}：{{ c.authority_note }}</div>
      <div v-if="c.open_findings" class="health-item-desc">
        {{ T.samePageFindings }}：{{ c.open_findings }}
        <span v-if="c.finding_types && c.finding_types.length">
          （{{ c.finding_types.join('、') }}）
        </span>
      </div>

      <div class="conflict-actions">
        <template v-if="editingId === c.issue_id">
          <t-input
            v-model="noteDraft"
            size="small"
            :placeholder="T.notePlaceholder"
            class="conflict-note"
          />
          <t-input-number v-model="priorityDraft" size="small" :min="0" :max="99" class="conflict-priority" />
          <t-button size="small" theme="primary" :loading="adjudicating" @click="adjudicate(c, 'resolved')">
            {{ T.resolve }}
          </t-button>
          <t-button size="small" variant="outline" :loading="adjudicating" @click="adjudicate(c, 'ignored')">
            {{ T.ignore }}
          </t-button>
        </template>
        <t-button v-else size="small" variant="text" @click="startEdit(c)">
          {{ T.adjudicate }}
        </t-button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  adjudicateWikiIssue,
  listWikiConflicts,
  type WikiConflictEntry,
} from '@/api/knowledge-base'

/**
 * 冲突登记簿（P2-2）。
 *
 * 一行 = 一条语义分歧（谁和谁冲突）+ 同一页上还开着的结构性发现（lint 台账）。
 * 两侧按 kb_id + page_id 关联 —— 语义冲突说「这两句话对不上」，结构性发现说
 * 「这页还有断链/空页面」，合在一起才是这一页真实的待办。
 *
 * 裁决要写清「以哪边为准、为什么」：只点「已解决」而不记依据，等于把分歧
 * 藏起来，下一次还会以另一种说法冒出来。
 *
 * 文案放在组件本地（不走全局 i18n）：另一个会话正在改语言包，同文件并发改动
 * 会互相踩；后续统一迁回 i18n。
 */
const props = defineProps<{ knowledgeBaseId: string }>()

const T = {
  title: '冲突登记簿',
  refresh: '刷新',
  filterPending: '待裁决',
  filterResolved: '已解决',
  filterIgnored: '已忽略',
  filterAll: '全部',
  statusLabels: {
    resolved: '已解决',
    ignored: '已忽略',
    pending: '待裁决',
  } as Record<string, string>,
  empty: '没有登记在案的冲突',
  priority: '优先级',
  note: '裁决依据',
  notePlaceholder: '以哪边为准、为什么（例：以新文档为准，旧文档已被替换）',
  samePageFindings: '同页待修',
  adjudicate: '裁决',
  resolve: '已解决',
  ignore: '忽略',
  typeLabels: {
    mixed_entities: '混了实体',
    contradictory_facts: '说法冲突',
    out_of_date: '内容过期',
    other: '其它',
  } as Record<string, string>,
}

const conflicts = ref<WikiConflictEntry[]>([])
const loading = ref(false)
const adjudicating = ref(false)
const editingId = ref('')
const noteDraft = ref('')
const priorityDraft = ref(0)

const typeLabel = (t: string) => T.typeLabels[t] || t
const statusLabel = (s: string) => T.statusLabels[s] || s

// 登记簿默认只看「待裁决」：已裁决的行是历史，不是当前待办。
// 但「全部」必须能看到 —— 否则同一页下周又冒出同一条分歧时，
// 没人记得上次的裁决依据是什么。
const statusFilter = ref('pending')

async function load() {
  loading.value = true
  try {
    const res = await listWikiConflicts(props.knowledgeBaseId, {
      status: statusFilter.value || undefined,
      limit: 100,
    })
    conflicts.value = res?.items || []
  } catch (e) {
    console.error('[wiki-conflicts] load failed', e)
    MessagePlugin.error(`${T.title}加载失败`)
  } finally {
    loading.value = false
  }
}

function startEdit(c: WikiConflictEntry) {
  editingId.value = c.issue_id
  noteDraft.value = c.authority_note || ''
  priorityDraft.value = c.authority_priority || 0
}

async function adjudicate(c: WikiConflictEntry, status: 'resolved' | 'ignored') {
  adjudicating.value = true
  try {
    await adjudicateWikiIssue(props.knowledgeBaseId, c.issue_id, {
      status,
      authority_priority: priorityDraft.value,
      authority_note: noteDraft.value,
    })
    MessagePlugin.success(status === 'resolved' ? `${c.slug}：${T.resolve}` : `${c.slug}：${T.ignore}`)
    editingId.value = ''
    await load()
  } catch (e) {
    MessagePlugin.error(`${T.adjudicate}失败`)
    console.error('[wiki-conflicts] adjudicate failed', e)
  } finally {
    adjudicating.value = false
  }
}

watch(statusFilter, () => {
  load()
})

onMounted(load)
</script>

<style scoped>
.conflict-filter {
  margin-left: 12px;
}

.conflict-register {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.conflict-item {
  border: 1px solid var(--td-component-border);
  border-radius: var(--td-radius-medium);
  padding: 10px 12px;
}

.conflict-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 8px;
  flex-wrap: wrap;
}

.conflict-note {
  flex: 1;
  min-width: 220px;
}

.conflict-priority {
  width: 96px;
}
</style>
