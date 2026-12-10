import assert from 'node:assert/strict'
import { beforeEach, test } from 'node:test'

import {
  hasLocalVaultRoot,
  resolveLocalSourceCandidates,
  resolveLocalSourcePath,
} from './localVaultPath.ts'

const KB = 'e15f1ef8-a664-43c8-9708-40333144072c'
const ATTACH = '/Users/xzmx/Downloads/知识库/语文/选题/邹老师材料经验/福建省中考考法全面汇总-专项训练/附件'
const PROJECT = '/Users/xzmx/Downloads/知识库/语文/选题/邹老师材料经验/福建省中考考法全面汇总-专项训练'

beforeEach(() => {
  ;(globalThis as any).window = {
    __RUNTIME_CONFIG__: { LOCAL_VAULT_ROOTS: { [KB]: [ATTACH, PROJECT] } },
  }
})

test('取件：folder_path 相对「附件」根时拼附件根', () => {
  const path = resolveLocalSourcePath(KB, '01-现代文阅读专项训练/考法05-情节概括', '真题3-春走老山界情节.md')
  assert.equal(path, `${ATTACH}/01-现代文阅读专项训练/考法05-情节概括/真题3-春走老山界情节.md`)
})

test('取件：folder_path 自带项目名前缀时改用项目根的父目录拼', () => {
  const path = resolveLocalSourcePath(
    KB,
    '福建省中考考法全面汇总-专项训练/附件/脉络梳理/象征双线型',
    '象-家-话-2015-招聘小偷.md',
  )
  assert.equal(
    path,
    '/Users/xzmx/Downloads/知识库/语文/选题/邹老师材料经验/福建省中考考法全面汇总-专项训练/附件/脉络梳理/象征双线型/象-家-话-2015-招聘小偷.md',
  )
})

test('取件：没有 folder_path 时只拼根目录与文件名', () => {
  assert.equal(resolveLocalSourcePath(KB, '', '某文件.md'), `${ATTACH}/某文件.md`)
})

test('取件：folder_path 前后斜杠都会被归一', () => {
  const path = resolveLocalSourcePath(KB, '/考法05-情节概括/', '真题3-春走老山界情节.md')
  assert.equal(path, `${ATTACH}/考法05-情节概括/真题3-春走老山界情节.md`)
})

test('取件：多根时给出多个候选路径', () => {
  const candidates = resolveLocalSourceCandidates(KB, '考法05-情节概括', 'a.md')
  assert.ok(candidates.length >= 2)
  assert.ok(candidates.every((c) => c.endsWith('/a.md')))
})

test('取件：知识库没配本地根目录时返回 null（入口不显示）', () => {
  assert.equal(resolveLocalSourcePath('not-configured-kb', 'a/b', 'c.md'), null)
  assert.equal(hasLocalVaultRoot('not-configured-kb'), false)
})

test('取件：缺知识库 id 或文件名时返回 null', () => {
  assert.equal(resolveLocalSourcePath(undefined, 'a/b', 'c.md'), null)
  assert.equal(resolveLocalSourcePath(KB, 'a/b', undefined), null)
})

test('取件：配了根目录的知识库入口可见', () => {
  assert.equal(hasLocalVaultRoot(KB), true)
})
