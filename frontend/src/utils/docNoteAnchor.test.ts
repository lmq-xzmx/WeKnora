import assert from 'node:assert/strict'
import test from 'node:test'

import {
  computeBlockId,
  hashBlockText,
  normalizeBlockText,
} from './docNoteAnchor.ts'

/**
 * 批注锚点的核心承诺：**在中间插一段，不改变别的段的锚点**。
 *
 * 这正是把锚点从「第几段」改成「正文哈希」的原因 —— 序号方案下，
 * 插一段会让后面所有批注静默错位，而界面上完全看不出异常。
 */
test('inserting a paragraph does not change other paragraphs anchors', () => {
  const before = ['第一段', '第二段', '第三段']
  const after = ['第一段', '插入的新段', '第二段', '第三段']

  const anchorsBefore = before.map((text, index) => computeBlockId(text, occurrenceOf(before, text, index)))
  const anchorsAfter = after.map((text, index) => computeBlockId(text, occurrenceOf(after, text, index)))

  // 第一段和第三段的位置变了（序号从 0/2 变成 0/3），锚点必须一样。
  assert.equal(anchorsBefore[0], anchorsAfter[0])
  assert.equal(anchorsBefore[2], anchorsAfter[3])
  // 第二段整体后移一位，锚点同样必须不变。
  assert.equal(anchorsBefore[1], anchorsAfter[2])
})

/**
 * 同一篇文档里两段一模一样的话，哈希一样 —— 必须靠出现序号区分，
 * 否则两条批注会互相串位，而这种错误在界面上完全看不出来。
 */
test('identical paragraphs get distinct anchors via occurrence index', () => {
  const first = computeBlockId('服务保障', 0)
  const second = computeBlockId('服务保障', 1)

  assert.notEqual(first, second)
  assert.equal(hashBlockText('服务保障'), hashBlockText('服务保障'))
})

/** 空白差异不应该让同一段文字算出两个锚点。 */
test('whitespace differences do not change the anchor', () => {
  assert.equal(
    computeBlockId('保密保障：工作数据调阅与保管行为规范', 0),
    computeBlockId('保密保障：工作数据调阅与保管行为规范\n', 0),
  )
  assert.equal(
    computeBlockId('一通审查意见 2 个月内处理完毕', 0),
    computeBlockId('一通审查意见  2 个月内处理完毕', 0),
  )
})

/** 不同的文字必须算出不同的锚点。 */
test('different text produces different anchors', () => {
  assert.notEqual(computeBlockId('发明专利申请', 0), computeBlockId('实用新型申请', 0))
})

/** 空文本归一化后不应产出锚点。 */
test('normalize collapses whitespace and trims', () => {
  assert.equal(normalizeBlockText('  a \n b  '), 'a b')
  assert.equal(normalizeBlockText(''), '')
})

/**
 * 哈希必须够宽：锚点撞车会让两个不同段落的批注互相串位，
 * 而这种错误在界面上完全看不出来（只表现为「批注挂错段」）。
 */
test('hash does not collide across many distinct blocks', () => {
  const seen = new Set<string>()
  for (let i = 0; i < 5000; i++) {
    seen.add(hashBlockText(`第 ${i} 段正文`))
  }
  assert.equal(seen.size, 5000)
})

/** occurrenceOf 计算某个文本在列表里是第几次出现。 */
function occurrenceOf(list: string[], text: string, index: number): number {
  let count = 0
  for (let i = 0; i <= index; i++) {
    if (list[i] === text) count++
  }
  return count - 1
}

// 相似度必须和后端一致：后端用它判断「段落还在不在」，前端用它决定
// 贴到哪里。两边算出不同的结果，后端说 stale、前端却找得到，就会出现
// 「明明有落点却待复核」的矛盾状态。
//
// DOM 相关的部分（findBlockByText）不在这里测 —— 本仓库的前端测试跑在
// node:test 上，没有 DOM 环境。贴位行为靠浏览器端到端验证。
import { normalizeForMatch, similarity } from './docNoteAnchor.ts'

test('normalizeForMatch drops decoration and all whitespace', () => {
  assert.equal(normalizeForMatch('**费用**约 4000 元'), '费用约4000元')
  assert.equal(normalizeForMatch('  费用约4000元  '), '费用约4000元')
})

test('similarity of identical text is 1', () => {
  assert.equal(similarity('费用约 4000 元。', '费用约 4000 元。'), 1)
})

test('similarity ignores decoration differences', () => {
  assert.equal(similarity('**费用**约 4000 元', '费用约4000元'), 1)
})

test('similarity of unrelated text is low', () => {
  const s = similarity('费用约 4000 元。', '本发明涉及一种碳纤维增强复合材料及其制备方法。')
  assert.ok(s < 0.2, `expected < 0.2, got ${s}`)
})

test('similarity survives a rewording', () => {
  const s = similarity('费用约 4000 元，具体视工作量而定。', '费用大约 4000 元，具体视工作量而定。')
  assert.ok(s > 0.8, `expected > 0.8, got ${s}`)
})
