import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const source = readFileSync(new URL('./KnowledgeBaseEditorModal.vue', import.meta.url), 'utf8')

test('editing a knowledge base closes the editor after a successful save', () => {
  assert.match(source, /emit\('success', kbId\)\s*handleClose\(\)/)
})

test('the first successful create stays open for follow-up configuration', () => {
  const createBranch = source.match(
    /if \(editorMode\.value === 'create'\) \{([\s\S]*?)^\s{4}\} else \{/m
  )?.[1]

  assert.ok(createBranch, 'expected to find the create branch')
  assert.doesNotMatch(createBranch, /handleClose\(\)/)
  assert.match(createBranch, /savedKbId\.value = createdKbId/)
})

test('save button labels distinguish create from save-and-close', () => {
  assert.match(
    source,
    /const saveButtonLabel = computed\(\(\) =>\s*editorMode\.value === 'create'\s*\? t\('knowledgeEditor\.buttons\.create'\)\s*: t\('knowledgeEditor\.buttons\.saveAndClose'\)\s*\)/
  )
})

test('shows a post-create hint after the first successful save', () => {
  assert.match(source, /const isPostCreateSession = computed\(\(\) => !!savedKbId\.value\)/)
  assert.match(source, /settings-footer-note/)
  assert.match(source, /knowledgeEditor\.postCreateHint\.followUpDesc/)
})

test('editing keeps the publication gate and the annotation switches', () => {
  // 后端把 wiki_config 整体覆盖：编辑时少带一个字段，那个设置就归零。
  // 「需人工审核后发布」曾经就是这样被悄悄抹掉的。
  const editBranch = source.match(/updateConfig\.wiki_config = \{([\s\S]*?)\n {10}\}/)?.[1]

  assert.ok(editBranch, 'expected to find the edit-mode wiki_config payload')
  assert.match(editBranch, /require_review: formData\.value\.wikiConfig\.requireReview \|\| false/)
  assert.match(editBranch, /doc_note_config: \{ \.\.\.DEFAULT_DOC_NOTE_CONFIG/)
})
