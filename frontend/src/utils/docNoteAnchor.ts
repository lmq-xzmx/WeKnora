/**
 * 批注锚点 —— 把「块」变成一个稳定的身份。
 *
 * ## 为什么不用序号
 *
 * WeKnora 的文档会被改：知识库文档被 agent 重写，wiki 页面被人在中间
 * 插一段。如果锚点是「第 12 段」，插一段之后第 12 段已经是别人了，
 * 批注会悄悄挂到一段作者从没读过的文字上 —— 而且看不出异常。
 *
 * ## 为什么用内容哈希
 *
 * 锚点改成「块正文的哈希」。插入一段不会改变别的段的正文，所以别的段的
 * 锚点纹丝不动。只有被改写的那一段会失去锚点 —— 这正是我们想要的信号：
 * 那一条批注确实该被重新审视。
 *
 * ## 同文重复怎么办
 *
 * 同一篇文档里两段一模一样的话（很常见：两个并列的「服务保障」）哈希也
 * 一样。用「第几次出现」消歧：`h:1a2b3c` 和 `h:1a2b3c#2`。
 *
 * 这有一个已知的边界：在两个同文段落之间插入第三段同文段落，会让后面
 * 那段的序号后移。选同文段落当锚点本身就没有更好的办法 —— 两段文字
 * 一字不差，本来就无法区分。我们选「序号会动」而不是「序号会重排所有
 * 段落」，因为后者会波及整篇文档。
 */

/** 承载批注锚点的属性名。 */
export const DOC_NOTE_ANCHOR_ATTR = 'data-doc-anchor'

/**
 * 可以被单独批注的块级元素。
 *
 * 嵌套的块（blockquote 里的 p、ul 里的 li）各自都有锚点；
 * 定位时取**最内层**那个，所以正文段落总是比它所在的引用块更精确。
 */
export const DOC_NOTE_BLOCK_SELECTOR = [
  'p',
  'h1',
  'h2',
  'h3',
  'h4',
  'h5',
  'h6',
  'li',
  'blockquote',
  'pre',
  'table',
  'th',
  'td',
].join(',')

/**
 * 归一化块正文。
 *
 * 只折叠空白、不改内容：哈希必须对「同样的字」稳定，
 * 但也不能把不同的字算成同一个。
 */
export function normalizeBlockText(text: string): string {
  return (text ?? '').replace(/\s+/g, ' ').trim()
}

/**
 * cyrb53 —— 一个 53 位的字符串哈希。
 *
 * 选它而不是 FNV-1a 32 位：批注锚点一旦撞车，两个不同段落的批注会
 * 互相串位，而这种错误在界面上完全看不出来（只表现为「批注挂错段」）。
 * 53 位让撞车概率低到可以忽略，代价只是几行代码。
 */
export function hashBlockText(text: string): string {
  const s = normalizeBlockText(text)
  let h1 = 0xdeadbeef
  let h2 = 0x41c6ce57
  for (let i = 0; i < s.length; i++) {
    const ch = s.charCodeAt(i)
    h1 = Math.imul(h1 ^ ch, 2654435761)
    h2 = Math.imul(h2 ^ ch, 1597334677)
  }
  h1 = Math.imul(h1 ^ (h1 >>> 16), 2246822507) ^ Math.imul(h2 ^ (h2 >>> 13), 3266489909)
  h2 = Math.imul(h2 ^ (h2 >>> 16), 2246822507) ^ Math.imul(h1 ^ (h1 >>> 13), 3266489909)
  const value = 4294967296 * (2097151 & h2) + (h1 >>> 0)
  return value.toString(36)
}

/**
 * 算出某个块文本的锚点 id。
 *
 * occurrence 是「同样的正文在本文档里第几次出现」，从 0 开始。
 */
export function computeBlockId(text: string, occurrence: number): string {
  const hash = hashBlockText(text)
  return occurrence > 0 ? `h:${hash}#${occurrence}` : `h:${hash}`
}

/**
 * 给容器里的每个块打上锚点。
 *
 * 返回打上了多少个块。容器内容变了就要重新调一次 ——
 * 重新打标是幂等的：先清掉旧锚点，再按当前正文重算。
 */
export function assignBlockAnchors(root: HTMLElement | null | undefined): number {
  if (!root) return 0

  // 先清掉上一轮的锚点，避免同一批 DOM 被反复打标时留下过期 id。
  root.querySelectorAll(`[${DOC_NOTE_ANCHOR_ATTR}]`).forEach((el) => {
    el.removeAttribute(DOC_NOTE_ANCHOR_ATTR)
  })

  const occurrences = new Map<string, number>()
  const blocks = root.querySelectorAll<HTMLElement>(DOC_NOTE_BLOCK_SELECTOR)
  blocks.forEach((el) => {
    const text = normalizeBlockText(blockTextWithoutBadges(el))
    // 空块（空段落、只有图片的表格单元）没有可批注的内容，跳过。
    if (!text) return
    const occurrence = occurrences.get(text) ?? 0
    occurrences.set(text, occurrence + 1)
    el.setAttribute(DOC_NOTE_ANCHOR_ATTR, computeBlockId(text, occurrence))
  })
  return blocks.length
}

/**
 * 取块的正文字符串，但**排除批注角标**。
 *
 * 角标是我们自己插进正文里的（一个带数字的小标签）。如果把它算进哈希，
 * 插入角标这一动作本身就会改变块的哈希 —— 于是打完标、画了角标之后，
 * 块的身份就变了，之前挂在这段上的批注再也找不到对应的块。
 *
 * 这就是为什么角标必须在打锚点**之前**被移除、并且哈希时必须忽略它：
 * 锚点只能由「作者写的正文」决定。
 */
function blockTextWithoutBadges(el: HTMLElement): string {
  const clone = el.cloneNode(true) as HTMLElement
  clone.querySelectorAll('.dna-badge').forEach((badge) => badge.remove())
  return clone.textContent ?? ''
}

/**
 * 从一个 DOM 节点向上找到它所属的块。
 *
 * 找不到返回 null —— 调用方应当放弃这次批注，而不是把它挂到整篇文档上。
 */
export function findAnchorBlock(node: Node | null): HTMLElement | null {
  let el: HTMLElement | null =
    node && node.nodeType === Node.TEXT_NODE
      ? (node.parentElement as HTMLElement | null)
      : (node as HTMLElement | null)
  while (el) {
    if (el.hasAttribute?.(DOC_NOTE_ANCHOR_ATTR)) return el
    el = el.parentElement
  }
  return null
}

/**
 * 选区在块内的字符偏移。
 *
 * 用块内的纯文本长度来算，和 zhongzhi 的做法一致：偏移只是「高亮哪一段」
 * 的提示，不是身份的一部分。
 */
export function offsetWithinBlock(blockEl: HTMLElement, container: Node, offset: number): number {
  let total = 0
  const walker = document.createTreeWalker(blockEl, NodeFilter.SHOW_TEXT)
  let n: Node | null
  while ((n = walker.nextNode())) {
    if (n === container) return total + offset
    total += (n.nodeValue ?? '').length
  }
  return total
}

/**
 * 归一化一段文字，供相似度比较。
 *
 * 与后端 `types.DocNoteNormalizeForMatch` 必须一致：去掉 markdown 装饰符、
 * **去掉全部空白**。空白的有无在这件事上不携带信息——「费用约 4000 元」
 * 和「费用约4000元」是同一句话。
 */
export function normalizeForMatch(text: string): string {
  return (text ?? '')
    .replace(/[*_`#>\~]/g, '')
    .replace(/\s+/g, '')
}

/**
 * 字符二元组集合。
 *
 * 用二元组而不是词：中文没有空格分词，二元组对中英文都能给出稳定的相关度，
 * 不需要引入分词依赖。
 */
export function bigrams(text: string): Set<string> {
  const out = new Set<string>()
  const runes = Array.from(text ?? '')
  if (runes.length === 0) return out
  if (runes.length === 1) {
    out.add(runes[0])
    return out
  }
  for (let i = 0; i + 1 < runes.length; i++) {
    out.add(runes[i] + runes[i + 1])
  }
  return out
}

/**
 * 两段文字的相似度（0 到 1）。
 *
 * Dice 系数：2|A∩B| / (|A|+|B|)。对长度差异不像 Jaccard 那么敏感，
 * 所以原文被扩写了一句之后相似度不会骤降。
 *
 * 与后端 `types.DocNoteSimilarity` 必须一致。
 */
export function similarity(a: string, b: string): number {
  const na = normalizeForMatch(a)
  const nb = normalizeForMatch(b)
  if (!na || !nb) return 0
  if (na === nb) return 1
  const ga = bigrams(na)
  const gb = bigrams(nb)
  if (ga.size === 0 || gb.size === 0) return 0
  let inter = 0
  ga.forEach((g) => {
    if (gb.has(g)) inter++
  })
  return (2 * inter) / (ga.size + gb.size)
}

/** 相似度阈值：与后端 `types.DocNoteMatchThreshold` 一致。 */
export const DOC_NOTE_MATCH_THRESHOLD = 0.8

/**
 * 在正文里按内容快照找回被批注的那一块。
 *
 * 锚点是内容哈希，正文一改写哈希就变了，批注会失去落点。后端在正文
 * 改写后会重新判断一次，但最终贴位由前端做——因为前端的「块」是 DOM
 * 节点，后端的「块」是 Markdown 段落，两边的切分标准根本不同。
 *
 * 贴位顺序：先按块 id 精确匹配，失败再按快照做文本相似匹配。两个都失败
 * 就把这条批注列进「待复核」——**它永远不会悄悄消失**。
 */
export function findBlockByText(
  root: HTMLElement | null | undefined,
  snapshot: string,
  threshold: number = DOC_NOTE_MATCH_THRESHOLD,
): string | null {
  if (!root) return null
  const snap = (snapshot ?? '').trim()
  if (!snap) return null
  let bestId: string | null = null
  let bestScore = 0
  root.querySelectorAll<HTMLElement>(DOC_NOTE_BLOCK_SELECTOR).forEach((el) => {
    const text = (el.textContent ?? '').trim()
    if (!text) return
    const s = similarity(snap, text)
    if (s > bestScore) {
      bestScore = s
      bestId = el.getAttribute(DOC_NOTE_ANCHOR_ATTR)
    }
  })
  if (!bestId || bestScore < threshold) return null
  return bestId
}
