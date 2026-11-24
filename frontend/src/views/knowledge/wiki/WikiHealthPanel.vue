<template>
  <div class="wiki-health-panel">
    <!-- 概览 -->
    <div class="health-summary">
      <div class="health-summary-head">
        <span class="health-total">{{ summary?.total ?? 0 }}</span>
        <span class="health-total-label">{{ T.issuesFound }}</span>
        <div class="health-actions">
          <t-button size="small" variant="outline" :loading="linting" @click="runLint('shallow')">
            {{ T.runLint }}
          </t-button>
          <t-tooltip :content="T.runLintDeepHint">
            <t-button size="small" variant="text" :loading="linting" @click="runLint('deep')">
              {{ T.runLintDeep }}
            </t-button>
          </t-tooltip>
          <t-button size="small" variant="outline" :loading="publishing" @click="publishAll">
            {{ T.publishAllDrafts }}
          </t-button>
        </div>
      </div>
      <div v-if="summary && Object.keys(summary.by_type || {}).length" class="health-by-type">
        <t-tag
          v-for="(count, type) in summary.by_type"
          :key="type"
          size="small"
          variant="light"
          :theme="type === 'broken_link' || type === 'stale_ref' ? 'danger' : 'warning'"
          class="health-type-tag"
        >
          {{ typeLabel(String(type)) }} · {{ count }}
        </t-tag>
      </div>
    </div>

    <!-- 草稿待发布 -->
    <div v-if="draftPages.length" class="health-drafts">
      <div class="health-section-title">
        {{ T.draftPages }} ({{ draftPages.length }})
      </div>
      <div v-for="page in draftPages" :key="page.slug" class="health-draft-row">
        <t-tooltip :content="page.title || page.slug">
          <span class="health-draft-slug">{{ page.slug }}</span>
        </t-tooltip>
        <t-button size="small" variant="text" @click="publishOne(page.slug)">{{ T.publish }}</t-button>
      </div>
    </div>

    <!-- 过期页（P2-1/P2-3）：源文档变了但页面没跟上 -->
    <div v-if="stalePages.length" class="health-drafts">
      <div class="health-section-title">
        {{ T.stalePages }} ({{ stalePages.length }})
        <t-button
          size="small"
          variant="text"
          :loading="recompiling"
          @click="recompileStale"
        >
          {{ T.recompile }}
        </t-button>
      </div>
      <div v-for="page in stalePages" :key="page.slug" class="health-draft-row">
        <t-tooltip :content="page.title || page.slug">
          <span class="health-draft-slug">{{ page.slug }}</span>
        </t-tooltip>
        <t-tag v-if="page.stale_reason === 'recompile_pending'" size="small" variant="light" theme="warning">
          {{ T.staleRecompilePending }}
        </t-tag>
        <t-button size="small" variant="text" @click="clearStale(page.slug)">
          {{ T.clearStale }}
        </t-button>
      </div>
    </div>

    <!-- 待发布版本（P1-5 闸门）：新内容等人批准后才替换线上内容 -->
    <div v-if="pendingVersions.length" class="health-drafts">
      <div class="health-section-title">
        {{ T.pendingVersions }} ({{ pendingVersions.length }})
        <t-button size="small" variant="text" :loading="loading" @click="refresh">
          {{ T.refresh }}
        </t-button>
      </div>
      <div v-for="v in pendingVersions" :key="v.id" class="health-draft-row">
        <t-tooltip :content="v.title || v.slug">
          <span class="health-draft-slug">{{ v.slug }}</span>
        </t-tooltip>
        <span class="health-item-target">{{ v.note || T.pendingDefaultNote }}</span>
        <t-button size="small" theme="primary" :loading="deciding" @click="approvePending(v)">
          {{ T.approve }}
        </t-button>
        <t-button size="small" variant="outline" :loading="deciding" @click="rejectPending(v)">
          {{ T.reject }}
        </t-button>
      </div>
    </div>

    <!-- 冲突登记簿（P2-2） -->
    <WikiConflictRegister :knowledge-base-id="knowledgeBaseId" />

    <!-- 批注待办：人工写在正文上的意见，以及被多人独立指出的同一处问题 -->
    <DocNoteQueuePanel :knowledge-base-id="knowledgeBaseId" />

    <!-- 问题清单 -->
    <div class="health-section-title">
      {{ T.findingsTitle }} ({{ findings.length }})
      <t-radio-group v-model="findingStatus" size="small" variant="light" class="conflict-filter">
        <t-radio-button value="open">{{ T.filterOpen }}</t-radio-button>
        <t-radio-button value="ignored">{{ T.filterIgnored }}</t-radio-button>
        <t-radio-button value="resolved">{{ T.filterResolved }}</t-radio-button>
        <t-radio-button value="">{{ T.filterAll }}</t-radio-button>
      </t-radio-group>
    </div>
    <t-loading v-if="loading" size="small" class="health-loading" />
    <div v-else-if="!findings.length" class="health-empty">{{ T.noIssues }}</div>
    <div v-else class="health-list">
      <div v-for="f in findings" :key="f.fingerprint" class="health-item">
        <div class="health-item-head">
          <t-tag size="small" variant="light" :theme="f.severity === 'error' ? 'danger' : 'warning'">
            {{ typeLabel(f.issue_type) }}
          </t-tag>
          <span class="health-item-slug">{{ f.slug }}</span>
          <span v-if="f.target_slug" class="health-item-target">→ {{ f.target_slug }}</span>
          <t-tag v-if="f.status === 'ignored'" size="small" variant="light" theme="default">
            {{ T.ignored }}
          </t-tag>
        </div>
        <div class="health-item-desc">{{ f.description }}</div>
        <div v-if="f.note" class="health-item-desc">{{ T.note }}：{{ f.note }}</div>

        <div class="health-item-actions">
          <template v-if="ignoringFingerprint === f.fingerprint">
            <t-input
              v-model="ignoreNote"
              size="small"
              :placeholder="T.ignoreNotePlaceholder"
              class="conflict-note"
            />
            <t-button size="small" theme="primary" :loading="ignoring" @click="ignore(f)">
              {{ T.confirmIgnore }}
            </t-button>
            <t-button size="small" variant="text" @click="ignoringFingerprint = ''">{{ T.cancel }}</t-button>
          </template>
          <t-button
            v-else-if="f.status === 'open'"
            size="small"
            variant="text"
            @click="startIgnore(f)"
          >
            {{ T.ignore }}
          </t-button>
          <t-button v-else size="small" variant="text" :loading="ignoring" @click="unignore(f)">
            {{ T.restore }}
          </t-button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  approveWikiPendingVersion,
  getWikiLintFindingSummary,
  listWikiPendingVersions,
  rejectWikiPendingVersion,
  listStaleWikiPages,
  listWikiLintFindings,
  recompileStaleWikiPages,
  publishAllWikiDraftPages,
  publishWikiPage,
  runWikiLint,
  setWikiPageStale,
  updateWikiFindingStatus,
  type WikiLintFinding,
  type WikiLintFindingSummary,
  type WikiPendingPageVersion,
} from '@/api/knowledge-base'
import { listWikiPages } from '@/api/wiki'
import WikiConflictRegister from './WikiConflictRegister.vue'
import DocNoteQueuePanel from './DocNoteQueuePanel.vue'

/**
 * Wiki 健康面板（台账 + 发布闸门）。
 *
 * 这个组件自带文案，不走全局 i18n —— 开发机上另有会话正在改五个语言包，
 * 同一文件并发改动会互相踩。集中在这里也便于后续统一迁回 i18n。
 */
const props = defineProps<{ knowledgeBaseId: string }>()

const T = {
  issuesFound: '个待处理问题',
  runLint: '体检',
  runLintDeep: '深度体检',
  runLintDeepHint: '深度体检会额外跑交叉引用检查，耗时约为普通体检的 80 倍，仅在需要全量报告时使用。',
  publishAllDrafts: '发布全部草稿',
  publish: '发布',
  draftPages: '待发布草稿页',
  stalePages: '可能已过期的页',
  clearStale: '撤销过期标记',
  recompile: '重新编译',
  findingsTitle: '结构问题清单',
  pendingVersions: '待复核的新版本',
  pendingDefaultNote: '自动生成的新版本，等待人工复核',
  approve: '批准',
  reject: '驳回',
  filterOpen: '待处理',
  filterIgnored: '已忽略',
  filterResolved: '已解决',
  filterAll: '全部',
  ignored: '已忽略',
  ignore: '忽略（误报）',
  note: '忽略原因',
  confirmIgnore: '确认忽略',
  restore: '恢复为待处理',
  cancel: '取消',
  ignoreNotePlaceholder: '为什么忽略（例：这条断链是有意保留的外部链接）',
  staleRecompilePending: '已重编译但未更新',
  noIssues: '没有待处理的问题',
  typeLabels: {
    broken_link: '断链',
    stale_ref: '失效引用',
    empty_content: '空页面',
    orphan_page: '孤儿页',
    missing_cross_ref: '缺交叉引用',
  } as Record<string, string>,
}

const summary = ref<WikiLintFindingSummary | null>(null)
const findings = ref<WikiLintFinding[]>([])
const draftPages = ref<{ slug: string; title: string }[]>([])
const stalePages = ref<{ slug: string; title: string; stale_reason?: string }[]>([])
const loading = ref(false)
const linting = ref(false)
const publishing = ref(false)
const recompiling = ref(false)
const findingStatus = ref('open')
const pendingVersions = ref<WikiPendingPageVersion[]>([])
const deciding = ref(false)
const ignoringFingerprint = ref('')
const ignoreNote = ref('')
const ignoring = ref(false)

const typeLabel = (t: string) => T.typeLabels[t] || t

async function refresh() {
  loading.value = true
  try {
    const [sum, list, pages, stale, pending] = await Promise.all([
      getWikiLintFindingSummary(props.knowledgeBaseId),
      listWikiLintFindings(props.knowledgeBaseId, {
        status: findingStatus.value || undefined,
        limit: 100,
      }),
      listWikiPages(props.knowledgeBaseId, { page: 1, page_size: 200 }),
      listStaleWikiPages(props.knowledgeBaseId, 100),
      listWikiPendingVersions(props.knowledgeBaseId, 50).catch(() => []),
    ])
    pendingVersions.value = (pending as WikiPendingPageVersion[]) || []
    summary.value = sum
    findings.value = list.items || []
    stalePages.value = (stale as any[]) || []
    const items = (pages as any)?.data?.items || (pages as any)?.items || []
    draftPages.value = items
      .filter((p: any) => p.status === 'draft')
      .map((p: any) => ({ slug: p.slug, title: p.title || '' }))
  } catch (e) {
    console.error('[wiki-health] refresh failed', e)
  } finally {
    loading.value = false
  }
}

async function runLint(depth: 'shallow' | 'deep') {
  linting.value = true
  try {
    const report: any = await runWikiLint(props.knowledgeBaseId, depth)
    MessagePlugin.success(
      `${T.runLint}：${report?.issues?.length ?? 0} 个问题，健康分 ${report?.health_score ?? 0}`,
    )
    await refresh()
  } catch (e) {
    MessagePlugin.error(`${T.runLint}失败`)
    console.error('[wiki-health] lint failed', e)
  } finally {
    linting.value = false
  }
}

async function publishOne(slug: string) {
  try {
    await publishWikiPage(props.knowledgeBaseId, slug)
    MessagePlugin.success(`${T.publish}：${slug}`)
    await refresh()
  } catch (e) {
    MessagePlugin.error(`${T.publish}失败`)
    console.error('[wiki-health] publish failed', e)
  }
}

async function publishAll() {
  publishing.value = true
  try {
    const res: any = await publishAllWikiDraftPages(props.knowledgeBaseId)
    MessagePlugin.success(`${T.publishAllDrafts}：${res?.published ?? 0} 页`)
    await refresh()
  } catch (e) {
    MessagePlugin.error(`${T.publishAllDrafts}失败`)
    console.error('[wiki-health] publish-all failed', e)
  } finally {
    publishing.value = false
  }
}

async function recompileStale() {
  recompiling.value = true
  try {
    const res: any = await recompileStaleWikiPages(props.knowledgeBaseId, 100)
    const pages = res?.pages ?? 0
    const documents = res?.documents ?? 0
    const skipped = res?.skipped ?? 0
    MessagePlugin.success(
      `${T.recompile}：${pages} 页过期，重新排队 ${documents} 篇源文档` +
        (skipped ? `；${skipped} 页没有源文档，跳过` : ''),
    )
    await refresh()
  } catch (e) {
    MessagePlugin.error(`${T.recompile}失败`)
    console.error('[wiki-health] recompile failed', e)
  } finally {
    recompiling.value = false
  }
}

async function clearStale(slug: string) {
  try {
    await setWikiPageStale(props.knowledgeBaseId, slug, false)
    MessagePlugin.success(`${T.clearStale}：${slug}`)
    await refresh()
  } catch (e) {
    MessagePlugin.error(`${T.clearStale}失败`)
    console.error('[wiki-health] clear stale failed', e)
  }
}

async function approvePending(v: WikiPendingPageVersion) {
  deciding.value = true
  try {
    await approveWikiPendingVersion(props.knowledgeBaseId, v.id)
    MessagePlugin.success(`${T.approve}：${v.slug}`)
    await refresh()
  } catch (e) {
    MessagePlugin.error(`${T.approve}失败`)
    console.error('[wiki-health] approve pending version failed', e)
  } finally {
    deciding.value = false
  }
}

async function rejectPending(v: WikiPendingPageVersion) {
  deciding.value = true
  try {
    await rejectWikiPendingVersion(props.knowledgeBaseId, v.id)
    MessagePlugin.success(`${T.reject}：${v.slug}`)
    await refresh()
  } catch (e) {
    MessagePlugin.error(`${T.reject}失败`)
    console.error('[wiki-health] reject pending version failed', e)
  } finally {
    deciding.value = false
  }
}

function startIgnore(f: WikiLintFinding) {
  ignoringFingerprint.value = f.fingerprint
  ignoreNote.value = f.note || ''
}

async function ignore(f: WikiLintFinding) {
  ignoring.value = true
  try {
    await updateWikiFindingStatus(props.knowledgeBaseId, f.fingerprint, {
      status: 'ignored',
      note: ignoreNote.value.trim(),
    })
    MessagePlugin.success(`${T.ignore}：${f.slug}`)
    ignoringFingerprint.value = ''
    await refresh()
  } catch (e) {
    MessagePlugin.error(`${T.ignore}失败`)
    console.error('[wiki-health] ignore finding failed', e)
  } finally {
    ignoring.value = false
  }
}

async function unignore(f: WikiLintFinding) {
  ignoring.value = true
  try {
    await updateWikiFindingStatus(props.knowledgeBaseId, f.fingerprint, { status: 'open' })
    MessagePlugin.success(`${T.restore}：${f.slug}`)
    await refresh()
  } catch (e) {
    MessagePlugin.error(`${T.restore}失败`)
    console.error('[wiki-health] unignore finding failed', e)
  } finally {
    ignoring.value = false
  }
}

watch(findingStatus, () => {
  refresh()
})

onMounted(refresh)

defineExpose({ refresh })
</script>

<style scoped>
.wiki-health-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.health-summary-head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.health-total {
  font-size: 22px;
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.health-total-label {
  color: var(--td-text-color-secondary);
  font-size: 13px;
  margin-right: auto;
}

.health-actions {
  display: flex;
  gap: 6px;
}

.health-by-type {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 10px;
}

.health-drafts {
  border: 1px solid var(--td-component-border);
  border-radius: var(--td-radius-medium);
  padding: 10px 12px;
}

.health-section-title {
  font-size: 13px;
  font-weight: 600;
  margin-bottom: 8px;
  color: var(--td-text-color-primary);
}

.health-draft-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 3px 0;
}

.health-draft-slug,
.health-item-slug {
  font-family: var(--td-font-family-medium, monospace);
  font-size: 12px;
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.health-item-target {
  font-size: 12px;
  color: var(--td-text-color-placeholder);
  font-family: monospace;
}

.health-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-height: 420px;
  overflow-y: auto;
}

.health-item {
  border-left: 3px solid var(--td-warning-color);
  padding: 6px 10px;
  background: var(--td-bg-color-secondary);
  border-radius: var(--td-radius-small);
}

.health-item-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 4px;
}

.health-item-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 6px;
  flex-wrap: wrap;
}

.health-item-desc {
  font-size: 12px;
  color: var(--td-text-color-secondary);
  line-height: 1.5;
}

.health-empty,
.health-loading {
  color: var(--td-text-color-placeholder);
  font-size: 13px;
  padding: 12px 0;
}
</style>
