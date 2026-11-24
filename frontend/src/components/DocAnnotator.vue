<script setup lang="ts">
/**
 * 文档批注 —— 挂在「块」上的讨论。
 *
 * ## 它做什么
 *
 * 在正文里选中一段话 → 冒出一个气泡 → 写一条批注 → 批注挂在那一段旁边。
 * 右侧面板列出全部批注，可以回复、可以跳回原文。
 *
 * ## 锚点怎么算的
 *
 * 锚点是**块正文的哈希**，不是「第几段」（见 utils/docNoteAnchor.ts）。
 * 因为 WeKnora 的文档会被改 —— 知识库文档被 agent 重写、wiki 页面被人
 * 插一段。用序号的话，插一段之后后面的批注会全部错位，而且看不出异常；
 * 用内容哈希的话，只有被改写的那一段会失去锚点 —— 那正是需要提醒人
 * 「这条批注对应的原文变了」的地方。
 *
 * ## 身份
 *
 * 走 JWT：批注人就是当前登录用户，没有匿名模式，也没有「第一次用请起名」
 * 的弹窗。名字由后端按 user_id 查出来写进批注。
 *
 * ## 回复线程
 *
 * 一条主题批注 + 若干回复 = 一个线程。回复继承主题的锚点，
 * 所以整个线程永远显示在它讨论的那一段旁边。
 */
import { computed, nextTick, onBeforeUnmount, onMounted, onUpdated, ref, watch } from 'vue'
import { MessagePlugin, DialogPlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'

import {
  createDocNote,
  deleteDocNote,
  getDocNoteConfig,
  listDocNotes,
  promoteDocNote,
  replyDocNote,
  updateDocNoteStatus,
  type DocNoteKind,
  type DocNoteStatus,
  type DocNoteTargetType,
  type DocNoteThread,
} from '@/api/doc-notes'
import type { DocNoteConfig } from '@/api/knowledge-base'
import { useAuthStore } from '@/stores/auth'
import {
  DOC_NOTE_ANCHOR_ATTR,
  DOC_NOTE_BLOCK_SELECTOR,
  assignBlockAnchors,
  findAnchorBlock,
  findBlockByText,
  offsetWithinBlock,
} from '@/utils/docNoteAnchor'

const props = defineProps<{
  /** 批注所属知识库 */
  kbId: string
  /** 批注目标类型 */
  targetType: DocNoteTargetType
  /** 批注目标 ID（文档 ID / wiki 页面 ID） */
  targetId: string
  /** 正文容器：渲染完成、装着正文的那个元素 */
  anchorRoot?: HTMLElement | null
}>()

const { t } = useI18n()
const authStore = useAuthStore()

/** 一个待写的批注：选区已确定，等用户落笔。 */
interface PendingNote {
  blockId: string
  quote: string
  /**
   * 被批注块的完整正文。
   *
   * 锚点是内容哈希，正文一改写就再也对不上。有了这份快照，
   * 系统才能在改写之后按相似度把批注接回去，而不是让它悄悄失去落点。
   */
  anchorText: string
  start: number
  end: number
  /** 气泡位置（视口坐标） */
  left: number
  top: number
}

const threads = ref<DocNoteThread[]>([])
const loading = ref(false)
/** 该知识库的批注开关 —— 决定界面上出现哪些操作。 */
const config = ref<DocNoteConfig | null>(null)
/** 本次要写的批注种类。 */
const draftKind = ref<DocNoteKind>('comment')
/** 正在转正的批注 id，避免重复点击。 */
const promotingId = ref('')
const resolvingId = ref('')
const submitting = ref(false)
const panelOpen = ref(false)
const pending = ref<PendingNote | null>(null)
/** 写作框是否已展开。气泡先出现，点它才展开写作框。 */
const composerOpen = ref(false)
const draft = ref('')
const replyDrafts = ref<Record<string, string>>({})
const replyingTo = ref<string | null>(null)

/** 当前用户 id —— 用来判断哪条批注是自己的（可删）。 */
const myUserId = computed(() => authStore.user?.id ?? '')

/**
 * 批注是否可用。
 *
 * 配置读回来之前先按「可用」处理：让配置成为开关，但不让配置接口的
 * 一次延迟把整个批注功能藏起来。等配置到了再纠正。
 */
const enabled = computed(() => config.value?.enabled !== false)

/** 当前可选的批注种类 —— 由知识库的开关决定。 */
const kindOptions = computed(() => {
  const all: { value: DocNoteKind; label: string }[] = [
    { value: 'comment', label: t('docAnnotator.kindComment') },
    { value: 'correction', label: t('docAnnotator.kindCorrection') },
    { value: 'fact', label: t('docAnnotator.kindFact') },
    { value: 'question', label: t('docAnnotator.kindQuestion') },
  ]
  const allowed = config.value?.allowed_kinds
  if (!allowed || !allowed.length) return all
  return all.filter((o) => allowed.includes(o.value))
})

/** 某条批注能否转正。 */
function canPromote(thread: DocNoteThread): boolean {
  if (!config.value?.promote_enabled) return false
  if (thread.status === 'promoted') return false
  const allowed = config.value.promote_allowed_kinds
  if (allowed?.length && !allowed.includes(thread.kind)) return false
  return true
}

/** 种类的人话标签。 */
function kindLabel(kind: DocNoteKind): string {
  return kindOptions.value.find((o) => o.value === kind)?.label ?? kind
}

/** 读取知识库的批注开关。 */
async function loadConfig() {
  if (!props.kbId) return
  try {
    config.value = await getDocNoteConfig(props.kbId)
  } catch (e) {
    // 读不到开关不该让批注不能用：按默认（全开）继续。
    console.error('[doc-annotator] 读取批注配置失败', e)
    config.value = null
  }
}

/**
 * 转正：把一条批注变成知识库里的源文档。
 *
 * 转正之后它进入正常管线 —— 可检索、影响问答、可被编译引用。
 * 也就是说，这条批注不再只是讨论，它开始影响系统输出。
 */
async function promote(threadId: string) {
  promotingId.value = threadId
  try {
    await promoteDocNote(props.kbId, threadId)
    MessagePlugin.success(t('docAnnotator.promoteDone'))
    await loadNotes()
  } catch (e) {
    console.error('[doc-annotator] 批注转正失败', e)
    MessagePlugin.error(t('docAnnotator.promoteFailed'))
  } finally {
    promotingId.value = ''
  }
}

/** 标记已解决 / 重新打开。 */
async function resolve(threadId: string) {
  resolvingId.value = threadId
  try {
    await updateDocNoteStatus(props.kbId, threadId, 'resolved')
    await loadNotes()
  } catch (e) {
    console.error('[doc-annotator] 更新批注状态失败', e)
    MessagePlugin.error(t('docAnnotator.resolveFailed'))
  } finally {
    resolvingId.value = ''
  }
}

/**
 * 这条批注最终贴在正文里的哪一块。
 *
 * 贴位顺序：先按块 id 精确匹配，失败再按内容快照做相似匹配。
 *
 * 为什么要第二步：锚点是内容哈希，正文一被改写哈希就变了，批注会失去
 * 落点。后端在改写后会重新判断一次并更新快照，但最终贴位必须由前端
 * 做——前端的「块」是 DOM 节点，后端的「块」是 Markdown 段落，两边的
 * 切分标准根本不同，后端算出来的位置前端认不出来。
 *
 * 两个都匹配不上就返回 null：这条批注会进「待复核」分组，而不是
 * **悄悄消失**。
 */
function resolveBlockId(thread: DocNoteThread): string | null {
  const root = props.anchorRoot
  if (!root) return thread.block_id || null
  if (thread.block_id) {
    const exact = root.querySelector(
      `[${DOC_NOTE_ANCHOR_ATTR}="${CSS.escape(thread.block_id)}"]`,
    )
    if (exact) return thread.block_id
  }
  if (thread.anchor_text) {
    const hit = findBlockByText(root, thread.anchor_text)
    if (hit) return hit
  }
  return null
}

/** 找不到落点的批注 —— 它们的段落可能已被改写或删除。 */
const orphanedThreads = computed(() =>
  threads.value.filter((thread) => {
    if (thread.status === 'resolved') return false
    return resolveBlockId(thread) === null
  }),
)

/** 每个块上的批注条数 —— 用来画角标。 */
const badgeCounts = computed(() => {
  const counts: Record<string, number> = {}
  for (const thread of threads.value) {
    // 已解决的批注不再占角标：它已经处理完了，继续占着只是噪声。
    if (thread.status === 'resolved') continue
    const key = resolveBlockId(thread)
    if (!key) continue
    counts[key] = (counts[key] ?? 0) + 1
  }
  return counts
})

const totalCount = computed(() => threads.value.length)

/* ── 正文与锚点 ─────────────────────────────────────────── */

/**
 * 重新给正文里的块打锚点，并重画角标。
 *
 * 内容一变就要重跑：块换了正文，锚点就换了。
 * assignBlockAnchors 是幂等的（先清旧锚点再重算），所以可以随便调。
 */
function syncAnchors() {
  const root = props.anchorRoot
  if (!root) return
  // 顺序要紧：**先摘角标，再打锚点，最后画角标**。
  // 角标是我们插进正文里的一个小标签，它一旦留在正文里，块的哈希就会变，
  // 于是「打完标 → 画角标」这一步本身把批注的落点改掉了 —— 批注会
  // 莫名其妙找不到自己对应的段落。
  removeBadges()
  assignBlockAnchors(root)
  renderBadges()
}

/** 摘掉正文里所有的批注角标。 */
function removeBadges() {
  const root = props.anchorRoot
  if (!root) return
  root.querySelectorAll('.dna-badge').forEach((el) => el.remove())
}

/**
 * 正文内容的指纹 —— 用来判断「正文是不是真的变了」。
 *
 * 必须排除角标：我们自己插角标、摘角标都是 DOM 变动，如果把它们算进
 * 指纹，观察器就会因为自己的动作而反复重打锚点。
 */
function contentSignature(root: HTMLElement): string {
  const clone = root.cloneNode(true) as HTMLElement
  clone.querySelectorAll('.dna-badge').forEach((badge) => badge.remove())
  const text = (clone.textContent ?? '').replace(/\s+/g, ' ')
  return `${clone.querySelectorAll(DOC_NOTE_BLOCK_SELECTOR).length}:${text.length}:${text.slice(0, 120)}`
}

/**
 * 监听正文变化，内容变了就重打锚点。
 *
 * 为什么不能只靠 onUpdated：正文是父组件用 v-html 渲染的，父组件换了
 * innerHTML 并不一定会让本组件重渲染（props 没变，Vue 会跳过）。那样
 * 锚点就会停在旧正文上 —— 批注还在，可它找不到自己该落在哪一段了。
 * 观察器盯的是实际 DOM，不管 Vue 那边怎么调度都���用。
 */
let observer: MutationObserver | null = null
let lastSignature = ''

function watchContent(root: HTMLElement) {
  observer?.disconnect()
  lastSignature = contentSignature(root)
  observer = new MutationObserver(() => {
    const current = props.anchorRoot
    if (!current) return
    const signature = contentSignature(current)
    if (signature === lastSignature) return
    lastSignature = signature
    syncAnchors()
  })
  observer.observe(root, { childList: true, subtree: true, characterData: true })
}

/** 角标：块右上角一个数字，点它能跳到面板里的那条批注。 */
function renderBadges() {
  const root = props.anchorRoot
  if (!root) return
  for (const [blockId, count] of Object.entries(badgeCounts.value)) {
    const block = root.querySelector<HTMLElement>(`[${DOC_NOTE_ANCHOR_ATTR}="${CSS.escape(blockId)}"]`)
    if (!block) continue
    const badge = document.createElement('button')
    badge.type = 'button'
    badge.className = 'dna-badge'
    badge.textContent = String(count)
    badge.title = t('docAnnotator.viewNotes')
    badge.addEventListener('click', (e) => {
      e.stopPropagation()
      panelOpen.value = true
      jumpTo(blockId)
    })
    block.appendChild(badge)
  }
}

/** 跳到某个块并闪一下。 */
function jumpTo(blockId: string) {
  const root = props.anchorRoot
  if (!root) return
  const block = root.querySelector<HTMLElement>(`[${DOC_NOTE_ANCHOR_ATTR}="${CSS.escape(blockId)}"]`)
  if (!block) return
  block.scrollIntoView({ behavior: 'smooth', block: 'center' })
  block.classList.remove('dna-flash')
  void block.offsetWidth
  block.classList.add('dna-flash')
}

/* ── 数据 ───────────────────────────────────────────────── */

async function loadNotes() {
  if (!props.kbId || !props.targetId) return
  loading.value = true
  try {
    threads.value = await listDocNotes(props.kbId, props.targetType, props.targetId)
    await nextTick()
    // 重打锚点而不是只画角标：读批注的时刻，正文的锚点可能还是旧的
    // （文档刚被改过）。
    syncAnchors()
  } catch (e) {
    console.error('[doc-annotator] 读取批注失败', e)
    MessagePlugin.error(t('docAnnotator.loadFailed'))
  } finally {
    loading.value = false
  }
}

async function submitNote() {
  const note = pending.value
  const content = draft.value.trim()
  if (!note || !content) return
  submitting.value = true
  try {
    await createDocNote(props.kbId, {
      kind: draftKind.value,
      target_type: props.targetType,
      target_id: props.targetId,
      block_id: note.blockId,
      quote: note.quote,
      anchor_text: note.anchorText,
      start_offset: note.start,
      end_offset: note.end,
      content,
    })
    draft.value = ''
    pending.value = null
    composerOpen.value = false
    await loadNotes()
  } catch (e) {
    console.error('[doc-annotator] 写入批注失败', e)
    MessagePlugin.error(t('docAnnotator.submitFailed'))
  } finally {
    submitting.value = false
  }
}

async function submitReply(threadId: string) {
  const content = (replyDrafts.value[threadId] ?? '').trim()
  if (!content) return
  submitting.value = true
  try {
    await replyDocNote(props.kbId, threadId, content)
    replyDrafts.value[threadId] = ''
    replyingTo.value = null
    await loadNotes()
  } catch (e) {
    console.error('[doc-annotator] 回复失败', e)
    MessagePlugin.error(t('docAnnotator.submitFailed'))
  } finally {
    submitting.value = false
  }
}

async function removeThread(threadId: string) {
  // 删除会连同整个回复线程一起没了 —— 先问一句。
  const confirmed = await new Promise<boolean>((resolve) => {
    const dialog = DialogPlugin.confirm({
      header: t('docAnnotator.delete'),
      body: t('docAnnotator.deleteConfirm'),
      theme: 'warning',
      confirmBtn: { content: t('docAnnotator.delete') },
      cancelBtn: { content: t('docAnnotator.cancel') },
      onConfirm: () => {
        resolve(true)
        dialog.hide()
      },
      onClose: () => resolve(false),
      onCancel: () => resolve(false),
    })
  })
  if (!confirmed) return

  try {
    await deleteDocNote(props.kbId, threadId)
    await loadNotes()
  } catch (e) {
    console.error('[doc-annotator] 删除批注失败', e)
    MessagePlugin.error(t('docAnnotator.deleteFailed'))
  }
}

/* ── 选区 → 气泡 ────────────────────────────────────────── */

function onMouseUp(event: MouseEvent) {
  // 批注自己的 UI 里松开鼠标不算「选中了正文」——否则在写作框里打完字
  // 一松手，写作框就被自己关掉了。
  const target = event.target as HTMLElement | null
  if (target?.closest?.('.dna-pop, .dna-panel, .dna-fab, .dna-badge, .dna-bubble')) return

  const sel = window.getSelection()
  if (!sel || sel.isCollapsed || !sel.rangeCount) {
    closeComposer()
    return
  }
  const text = sel.toString().trim()
  if (!text) {
    closeComposer()
    return
  }
  const range = sel.getRangeAt(0)
  const block = findAnchorBlock(range.startContainer)
  if (!block) {
    // 选区落在正文之外（标题栏、导航）——不批注。
    closeComposer()
    return
  }
  const rect = range.getBoundingClientRect()
  pending.value = {
    blockId: block.getAttribute(DOC_NOTE_ANCHOR_ATTR) ?? '',
    quote: text.slice(0, 300),
    anchorText: (block.textContent ?? '').trim().slice(0, 2000),
    start: offsetWithinBlock(block, range.startContainer, range.startOffset),
    end: offsetWithinBlock(block, range.endContainer, range.endOffset),
    left: rect.left,
    top: rect.bottom,
  }
}

function openComposer() {
  if (!pending.value) return
  draft.value = ''
  composerOpen.value = true
}

function closeComposer() {
  pending.value = null
  composerOpen.value = false
  draft.value = ''
}

/**
 * 写作框的位置。
 *
 * 贴着选区下方，但要被夹在视口里 —— 选区在页面最底部时，写作框不能跑出
 * 屏幕，否则用户看不见自己打的字。
 */
const popPosition = computed(() => {
  const note = pending.value
  if (!note) return { left: 16, top: 16 }
  const width = 320
  const left = Math.max(12, Math.min(note.left, window.innerWidth - width - 12))
  const top = Math.max(12, Math.min(note.top + 6, window.innerHeight - 220))
  return { left, top }
})

/* ── 生命周期 ───────────────────────────────────────────── */

onMounted(async () => {
  await loadConfig()
  await loadNotes()
  syncAnchors()
  if (props.anchorRoot) watchContent(props.anchorRoot)
  document.addEventListener('mouseup', onMouseUp)
})

// 正文重新渲染后（v-html 换了内容）要重打锚点。
onUpdated(() => {
  syncAnchors()
})

onBeforeUnmount(() => {
  document.removeEventListener('mouseup', onMouseUp)
  observer?.disconnect()
  observer = null
})

// 换了文档就换一套批注。
watch(
  () => [props.kbId, props.targetType, props.targetId],
  async () => {
    await loadNotes()
    syncAnchors()
  },
)

watch(
  () => props.anchorRoot,
  (root) => {
    syncAnchors()
    if (root) watchContent(root)
  },
)

function formatTime(value: string): string {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => (n < 10 ? '0' : '') + n
  return `${d.getMonth() + 1}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}
</script>

<template>
  <div class="dna-root">
    <!-- 悬浮按钮 -->
    <button
      v-if="enabled"
      type="button"
      class="dna-fab"
      :title="t('docAnnotator.openPanel')"
      @click="panelOpen = !panelOpen"
    >
      💬 {{ t('docAnnotator.title') }}
      <b v-if="totalCount">{{ totalCount }}</b>
    </button>

    <!-- 侧栏 -->
    <aside v-if="enabled" class="dna-panel" :class="{ 'dna-panel--open': panelOpen }">
      <div class="dna-panel__head">
        <h3>{{ t('docAnnotator.title') }}</h3>
        <button type="button" class="dna-panel__close" @click="panelOpen = false">×</button>
      </div>
      <div class="dna-panel__list">
        <!-- 待复核：段落被改写或删除，批注失去了落点。
             它们不会被丢掉，只是从正文里挪到这里等人看一眼。 -->
        <div v-if="orphanedThreads.length" class="dna-orphans">
          <p class="dna-orphans__title">
            {{ t('docAnnotator.needsReview') }} ({{ orphanedThreads.length }})
          </p>
          <div v-for="thread in orphanedThreads" :key="thread.id" class="dna-orphan">
            <p class="dna-orphan__who">
              {{ thread.user_name || t('docAnnotator.anonymous') }}
              <time>{{ formatTime(thread.created_at) }}</time>
            </p>
            <p v-if="thread.quote" class="dna-quote">{{ thread.quote }}</p>
            <p class="dna-content">{{ thread.content }}</p>
          </div>
        </div>
        <p v-if="loading" class="dna-empty">{{ t('docAnnotator.loading') }}</p>
        <p v-else-if="!threads.length" class="dna-empty">
          {{ t('docAnnotator.empty') }}
        </p>
        <div
          v-for="thread in threads"
          :key="thread.id"
          class="dna-thread"
          :class="{ 'dna-thread--own': thread.user_id === myUserId }"
        >
          <div class="dna-thread__head">
            <b>{{ thread.user_name || t('docAnnotator.anonymous') }}</b>
            <span v-if="thread.kind && thread.kind !== 'comment'" class="dna-kind-tag">
              {{ kindLabel(thread.kind) }}
            </span>
            <span v-if="thread.status === 'stale'" class="dna-kind-tag dna-kind-tag--warn">
              {{ t('docAnnotator.stale') }}
            </span>
            <span v-else-if="thread.status === 'promoted'" class="dna-kind-tag dna-kind-tag--ok">
              {{ t('docAnnotator.promoted') }}
            </span>
            <span v-else-if="thread.status === 'resolved'" class="dna-kind-tag">
              {{ t('docAnnotator.resolved') }}
            </span>
            <time>{{ formatTime(thread.created_at) }}</time>
          </div>
          <p v-if="thread.quote" class="dna-quote" @click="jumpTo(thread.block_id)">
            {{ thread.quote }}
          </p>
          <p class="dna-content">{{ thread.content }}</p>

          <div v-if="thread.replies?.length" class="dna-replies">
            <div v-for="reply in thread.replies" :key="reply.id" class="dna-reply">
              <div class="dna-thread__head">
                <b>{{ reply.user_name || t('docAnnotator.anonymous') }}</b>
                <time>{{ formatTime(reply.created_at) }}</time>
              </div>
              <p class="dna-content">{{ reply.content }}</p>
            </div>
          </div>

          <div class="dna-thread__actions">
            <button type="button" class="dna-link" @click="replyingTo = replyingTo === thread.id ? null : thread.id">
              {{ t('docAnnotator.reply') }}
            </button>
            <button
              v-if="canPromote(thread)"
              type="button"
              class="dna-link"
              :disabled="promotingId === thread.id"
              @click="promote(thread.id)"
            >
              {{ promotingId === thread.id ? t('docAnnotator.promoting') : t('docAnnotator.promote') }}
            </button>
            <button
              v-if="thread.status !== 'resolved'"
              type="button"
              class="dna-link"
              :disabled="resolvingId === thread.id"
              @click="resolve(thread.id)"
            >
              {{ t('docAnnotator.resolve') }}
            </button>
            <button
              v-if="thread.user_id === myUserId"
              type="button"
              class="dna-link dna-link--danger"
              @click="removeThread(thread.id)"
            >
              {{ t('docAnnotator.delete') }}
            </button>
          </div>

          <div v-if="replyingTo === thread.id" class="dna-reply-box">
            <textarea
              v-model="replyDrafts[thread.id]"
              rows="3"
              :placeholder="t('docAnnotator.replyPlaceholder')"
            />
            <div class="dna-reply-box__actions">
              <button type="button" class="dna-btn" @click="replyingTo = null">
                {{ t('docAnnotator.cancel') }}
              </button>
              <button
                type="button"
                class="dna-btn dna-btn--primary"
                :disabled="submitting || !(replyDrafts[thread.id] ?? '').trim()"
                @click="submitReply(thread.id)"
              >
                {{ t('docAnnotator.send') }}
              </button>
            </div>
          </div>
        </div>
      </div>
    </aside>

    <!-- 选区气泡 -->
    <button
      v-if="enabled && pending && !composerOpen && pending.blockId"
      type="button"
      class="dna-bubble"
      :style="{ left: `${pending.left}px`, top: `${pending.top + 6}px` }"
      @mousedown.prevent
      @click="openComposer"
    >
      💬 {{ t('docAnnotator.write') }}
    </button>

    <!-- 写作框 -->
    <div
      v-if="enabled && pending && composerOpen && pending.blockId"
      class="dna-pop"
      :style="{ left: `${popPosition.left}px`, top: `${popPosition.top}px` }"
    >
      <p v-if="pending.quote" class="dna-pop__quote">{{ pending.quote }}</p>
      <div v-if="kindOptions.length > 1" class="dna-pop__kinds">
        <label v-for="opt in kindOptions" :key="opt.value" class="dna-kind">
          <input
            type="radio"
            name="dna-kind"
            :value="opt.value"
            :checked="draftKind === opt.value"
            @change="draftKind = opt.value"
          />
          <span>{{ opt.label }}</span>
        </label>
      </div>
      <textarea
        v-model="draft"
        rows="4"
        :placeholder="t('docAnnotator.placeholder')"
        @keydown.ctrl.enter="submitNote"
        @keydown.meta.enter="submitNote"
      />
      <div class="dna-pop__actions">
        <button type="button" class="dna-btn" @click="closeComposer">{{ t('docAnnotator.cancel') }}</button>
        <button
          type="button"
          class="dna-btn dna-btn--primary"
          :disabled="submitting || !draft.trim()"
          @click="submitNote"
        >
          {{ t('docAnnotator.publish') }}
        </button>
      </div>
    </div>
  </div>
</template>

<style>
/*
 * 批注的样式全部用 dna- 前缀，且**不加 scoped**。
 * 角标是直接插进正文 DOM 的（正文是 v-html 渲染的，scoped 的属性选择器
 * 匹配不到），所以样式必须是全局的。前缀保证不污染页面其它部分。
 */
.dna-root {
  --dna-ink: #1f2430;
  --dna-muted: #6b7280;
  --dna-accent: #4338ca;
}

.dna-fab {
  position: fixed;
  right: 22px;
  bottom: 22px;
  z-index: 2147483000;
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 11px 17px;
  border: none;
  border-radius: 999px;
  background: var(--dna-accent);
  color: #fff;
  font: 600 13.5px/1 -apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif;
  box-shadow: 0 6px 20px rgba(67, 56, 202, 0.32);
  cursor: pointer;
}

.dna-fab:hover {
  background: #3730a3;
}

.dna-fab b {
  font-weight: 700;
  font-size: 15px;
}

.dna-panel {
  position: fixed;
  top: 0;
  right: 0;
  bottom: 0;
  width: 360px;
  max-width: 88vw;
  z-index: 2147482999;
  display: none;
  flex-direction: column;
  background: #fff;
  border-left: 1px solid #e5e7eb;
  box-shadow: -8px 0 28px rgba(16, 24, 40, 0.12);
  color: var(--dna-ink);
  font: 14px/1.7 -apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei', sans-serif;
}

.dna-panel--open {
  display: flex;
}

.dna-panel__head {
  flex: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 16px 16px 12px;
  border-bottom: 1px solid #eef0f4;
}

.dna-panel__head h3 {
  margin: 0;
  font-size: 15px;
}

.dna-panel__close {
  border: none;
  background: none;
  font-size: 18px;
  line-height: 1;
  color: #9ca3af;
  cursor: pointer;
}

.dna-panel__list {
  flex: 1;
  overflow-y: auto;
  padding: 12px 14px 40px;
}

.dna-thread {
  border: 1px solid #e5e7eb;
  border-radius: 9px;
  padding: 10px 12px;
  margin-bottom: 10px;
  background: #fcfcfd;
}

.dna-thread--own {
  background: #f5f6ff;
  border-color: #dcdffb;
}

.dna-thread__head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12px;
  color: var(--dna-muted);
  margin-bottom: 5px;
}

.dna-thread__head b {
  color: var(--dna-accent);
  font-weight: 600;
}

.dna-thread__head time {
  font-size: 11px;
  color: #9ca3af;
  margin-left: auto;
}

.dna-quote {
  margin: 0 0 6px;
  padding: 5px 9px;
  border-left: 3px solid #d6d9e0;
  background: #f6f7f9;
  border-radius: 0 5px 5px 0;
  color: #4b5563;
  font-size: 12.5px;
  line-height: 1.6;
  cursor: pointer;
}

.dna-content {
  margin: 0;
  font-size: 13.5px;
  line-height: 1.75;
  white-space: pre-wrap;
  word-break: break-word;
}

.dna-replies {
  margin-top: 8px;
  padding-left: 10px;
  border-left: 2px solid #e5e7eb;
}

.dna-reply {
  margin-bottom: 6px;
}

.dna-orphans {
  border-left: 3px solid var(--td-warning-color);
  padding: 6px 10px;
  margin-bottom: 12px;
  background: var(--td-bg-color-secondary);
  border-radius: var(--td-radius-small);
}

.dna-orphans__title {
  font-size: 12px;
  font-weight: 600;
  color: var(--td-text-color-secondary);
  margin-bottom: 6px;
}

.dna-orphan {
  padding: 4px 0;
}

.dna-orphan__who {
  font-size: 12px;
  color: var(--td-text-color-secondary);
  display: flex;
  gap: 8px;
}

.dna-thread__actions {
  display: flex;
  gap: 12px;
  margin-top: 7px;
}

.dna-link {
  border: none;
  background: none;
  padding: 0;
  font-size: 12px;
  color: var(--dna-accent);
  cursor: pointer;
}

.dna-link--danger {
  color: #b91c1c;
}

.dna-reply-box {
  margin-top: 8px;
}

.dna-reply-box textarea,
.dna-pop textarea {
  width: 100%;
  box-sizing: border-box;
  resize: vertical;
  padding: 8px 10px;
  border: 1px solid #d1d5db;
  border-radius: 7px;
  font: 13px/1.65 inherit;
}

.dna-reply-box__actions,
.dna-pop__actions {
  display: flex;
  gap: 8px;
  margin-top: 8px;
}

.dna-btn {
  flex: 1;
  padding: 7px;
  border: 1px solid #d1d5db;
  border-radius: 7px;
  background: #fff;
  color: #374151;
  font-size: 13px;
  cursor: pointer;
}

.dna-btn--primary {
  border: none;
  background: var(--dna-accent);
  color: #fff;
}

.dna-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.dna-empty {
  color: #9ca3af;
  font-size: 13px;
  text-align: center;
  padding: 36px 10px;
  line-height: 1.9;
}

.dna-bubble {
  position: fixed;
  z-index: 2147483001;
  background: var(--dna-ink);
  color: #fff;
  border: none;
  border-radius: 7px;
  padding: 6px 12px;
  font-size: 12.5px;
  cursor: pointer;
  box-shadow: 0 4px 14px rgba(0, 0, 0, 0.24);
  white-space: nowrap;
}

.dna-bubble:hover {
  background: #111;
}

.dna-pop {
  position: fixed;
  z-index: 2147483002;
  width: 320px;
  padding: 12px;
  background: #fff;
  border: 1px solid #d7dbe2;
  border-radius: 10px;
  box-shadow: 0 10px 30px rgba(16, 24, 40, 0.18);
}

.dna-pop__quote {
  margin: 0 0 8px;
  padding: 5px 9px;
  border-left: 3px solid var(--dna-accent);
  background: #f5f6ff;
  border-radius: 0 5px 5px 0;
  color: #4b5563;
  font-size: 12px;
  max-height: 56px;
  overflow: hidden;
}

.dna-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 17px;
  height: 17px;
  padding: 0 5px;
  margin-left: 5px;
  vertical-align: middle;
  border: none;
  border-radius: 9px;
  background: #f59e0b;
  color: #fff;
  font: 700 10.5px/1 inherit;
  cursor: pointer;
}

.dna-flash {
  animation: dnaflash 1.5s ease-out;
}

@keyframes dnaflash {
  0% {
    background: #fffbeb;
  }
  100% {
    background: transparent;
  }
}
</style>
