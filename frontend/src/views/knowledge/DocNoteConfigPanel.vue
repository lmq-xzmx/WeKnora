<template>
  <div class="doc-note-config">
    <div class="form-item">
      <label class="form-label">启用批注</label>
      <p class="form-tip">
        总开关。关闭后不显示批注入口，也拒绝写入；已写下的批注会保留，重新开启后仍在。
      </p>
      <t-switch :value="cfg.enabled" @change="(v) => patch('enabled', v)" />
    </div>

    <template v-if="cfg.enabled">
      <!-- 写入 -->
      <div class="config-group">
        <div class="config-group-title">写批注</div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">允许只读成员写批注</span>
            <span class="config-row-hint">
              讨论与复核是这个功能的主要用途；若只允许有写权限的人写，请关闭。
            </span>
          </div>
          <t-switch :value="cfg.allow_viewer_write" @change="(v) => patch('allow_viewer_write', v)" />
        </div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">允许的批注种类</span>
            <span class="config-row-hint">
              「评论」只是单纯的意见；「纠错」断言原文有错；「补充事实」断言原文没写的事；「提问」请求澄清。
              只有「纠错」和「补充事实」能被转正。
            </span>
          </div>
          <t-checkbox-group
            :value="cfg.allowed_kinds"
            class="config-checks"
            @change="(v) => patch('allowed_kinds', v as DocNoteKind[])"
          >
            <t-checkbox value="comment">评论</t-checkbox>
            <t-checkbox value="correction">纠错</t-checkbox>
            <t-checkbox value="fact">补充事实</t-checkbox>
            <t-checkbox value="question">提问</t-checkbox>
          </t-checkbox-group>
        </div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">每人每分钟写批注上限</span>
            <span class="config-row-hint">0 表示用系统默认（30 条）。</span>
          </div>
          <t-input-number :value="cfg.rate_limit_per_minute" :min="0" :max="600" style="width: 140px"
            @change="(v) => patch('rate_limit_per_minute', Number(v) || 0)" />
        </div>
      </div>

      <!-- 转正 -->
      <div class="config-group">
        <div class="config-group-title">转正（把批注变成知识）</div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">启用转正</span>
            <span class="config-row-hint">
              转正会把一条批注写成知识库里的源文档，从此走正常管线：可检索、影响问答、可被编译引用。
              这是唯一不削弱「事实必须有来源支撑」这条硬规则、让人的修正进入系统输出的办法。
            </span>
          </div>
          <t-switch :value="cfg.promote_enabled" @change="(v) => patch('promote_enabled', v)" />
        </div>

        <template v-if="cfg.promote_enabled">
          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">转正需要写权限</span>
              <span class="config-row-hint">转正会改变共享知识。关闭后任何能写批注的人都能转正。</span>
            </div>
            <t-switch :value="cfg.promote_require_write" @change="(v) => patch('promote_require_write', v)" />
          </div>

          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">允许转正的种类</span>
              <span class="config-row-hint">只有带「断言」的批注能被转正。默认只允许纠错和补充事实。</span>
            </div>
            <t-checkbox-group
              :value="cfg.promote_allowed_kinds"
              class="config-checks"
              @change="(v) => patch('promote_allowed_kinds', v as DocNoteKind[])"
            >
              <t-checkbox value="comment">评论</t-checkbox>
              <t-checkbox value="correction">纠错</t-checkbox>
              <t-checkbox value="fact">补充事实</t-checkbox>
              <t-checkbox value="question">提问</t-checkbox>
            </t-checkbox-group>
          </div>

          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">转正落点</span>
              <span class="config-row-hint">
                  「进知识库本体」：转正文档成为一等源，可被检索、直接影响问答。
                ⚠️ 默认关闭：新增的转正文档会与它所修正的原文并存，两份都能被检索到，
                两者矛盾时答案会自相矛盾 —— 这是这套功能最伤客户信任的失败方式。
                正确的做法是原地修订原文（正在做），那之前不要开这一项。
                「定向到那一页」：把它挂到被批注的页面上，让下一次编译这一页时看到它。
              </span>
            </div>
            <t-checkbox-group
              :value="cfg.promote_targets"
              class="config-checks"
              @change="(v) => patch('promote_targets', v as ('knowledge' | 'wiki_page')[])"
            >
              <t-checkbox value="knowledge">进知识库本体</t-checkbox>
              <t-checkbox value="wiki_page">定向到那一页</t-checkbox>
            </t-checkbox-group>
          </div>

          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">转正后成为一等源文档</span>
              <span class="config-row-hint">关闭后转正文档只对 wiki 编译可见，不进检索。</span>
            </div>
            <t-switch :value="cfg.promote_as_first_class_source"
              @change="(v) => patch('promote_as_first_class_source', v)" />
          </div>

          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">定向挂到被批注的那一页</span>
              <span class="config-row-hint">
                这是「这条修正改变了这一页」与「这条修正只是进了知识库」的区别。
              </span>
            </div>
            <t-switch :value="cfg.promote_direct_to_page" @change="(v) => patch('promote_direct_to_page', v)" />
          </div>

          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">转正后自动标记该页待重编译</span>
              <span class="config-row-hint">
                重编译要花模型调用，所以默认关闭：关闭时页面进入「可能已过期」清单，由人决定何时重编译。
              </span>
            </div>
            <t-switch :value="cfg.auto_recompile" @change="(v) => patch('auto_recompile', v)" />
          </div>

          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">每人每分钟转正上限</span>
              <span class="config-row-hint">0 表示用系统默认（10 次）。转正会触发编译，单独限流。</span>
            </div>
            <t-input-number :value="cfg.promote_rate_limit_per_minute" :min="0" :max="120" style="width: 140px"
              @change="(v) => patch('promote_rate_limit_per_minute', Number(v) || 0)" />
          </div>
        </template>
      </div>

      <!-- 注入 -->
      <div class="config-group">
        <div class="config-group-title">注入编译</div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">把转正内容注入 wiki 编译</span>
            <span class="config-row-hint">
              关闭时转正内容仍可被检索，但不会主动进入页面的重编译。
            </span>
          </div>
          <t-switch :value="cfg.injection_enabled" @change="(v) => patch('injection_enabled', v)" />
        </div>

        <template v-if="cfg.injection_enabled">
          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">注入通道</span>
              <span class="config-row-hint">
                「作为源材料」：转正文档的片段挂到该页，走和其他源一样的引用规则，最稳。
                「作为该页指令」：批注原文直接作为这一页的编写指令，即使引用没落到这一页也能生效。
                两者同时开是有意冗余：源材料带内容，指令带意图（人到底想改什么）。
              </span>
            </div>
            <t-radio-group :value="cfg.injection_channel" class="config-radio" @change="(v) => patch('injection_channel', v)">
              <t-radio-button value="addition">仅源材料</t-radio-button>
              <t-radio-button value="instructions">仅指令</t-radio-button>
              <t-radio-button value="addition+instructions">两者</t-radio-button>
            </t-radio-group>
          </div>

          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">每页最多注入条数</span>
              <span class="config-row-hint">
                防止讨论很多的一页把真正的源材料淹掉。0 表示用系统默认（5 条）。
              </span>
            </div>
            <t-input-number :value="cfg.injection_max_per_page" :min="0" :max="50" style="width: 140px"
              @change="(v) => patch('injection_max_per_page', Number(v) || 0)" />
          </div>

          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">带上被批注的原文</span>
              <span class="config-row-hint">让模型看到「在改哪一段」，而不只是「改成什么」。</span>
            </div>
            <t-switch :value="cfg.injection_include_quote" @change="(v) => patch('injection_include_quote', v)" />
          </div>

          <div class="config-row">
            <div class="config-row-text">
              <span class="config-row-label">注入导致的改写必须人工审批</span>
              <span class="config-row-hint">
                无论知识库本身的「需人工审核后发布」怎么设，注入引起的改动都要先过审批。
              </span>
            </div>
            <t-switch :value="cfg.injection_require_review" @change="(v) => patch('injection_require_review', v)" />
          </div>
        </template>
      </div>

      <!-- 锚点 -->
      <div class="config-group">
        <div class="config-group-title">锚点</div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">正文被改写后自动重挂载批注</span>
            <span class="config-row-hint">
              锚点是内容哈希，段落一改写批注就会失去落点。重挂载按相似度把批注接回改写后的段落；
              接不回去的标成「待复核」，而不是悄悄丢掉。
            </span>
          </div>
          <t-switch :value="cfg.reanchor_enabled" @change="(v) => patch('reanchor_enabled', v)" />
        </div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">重挂载相似度阈值</span>
            <span class="config-row-hint">0 表示用系统默认（0.8）。阈值越低越容易接错，越高越容易判为「段落已改写」。</span>
          </div>
          <t-input-number :value="cfg.reanchor_similarity" :min="0" :max="1" :step="0.05" style="width: 140px"
            @change="(v) => patch('reanchor_similarity', Number(v) || 0)" />
        </div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">改写后自动关闭批注</span>
            <span class="config-row-hint">
              默认关闭：改写是否采纳了批注的意见，是人的判断。
            </span>
          </div>
          <t-switch :value="cfg.auto_resolve_on_rewrite" @change="(v) => patch('auto_resolve_on_rewrite', v)" />
        </div>
      </div>

      <!-- 呈现 -->
      <div class="config-group">
        <div class="config-group-title">呈现</div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">显示批注待办面板</span>
            <span class="config-row-hint">列出还没处理完的批注，供复核人员清理。</span>
          </div>
          <t-switch :value="cfg.panel_enabled" @change="(v) => patch('panel_enabled', v)" />
        </div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">待办面板范围</span>
            <span class="config-row-hint">「当前页」只列正在看的这一页；「整个知识库」跨页面汇总。</span>
          </div>
          <t-radio-group :value="cfg.panel_scope" class="config-radio" @change="(v) => patch('panel_scope', v)">
            <t-radio-button value="page">当前页</t-radio-button>
            <t-radio-button value="knowledge_base">整个知识库</t-radio-button>
          </t-radio-group>
        </div>
      </div>

      <!-- 洞察 -->
      <div class="config-group">
        <div class="config-group-title">洞察</div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">生成知识缺口报告</span>
            <span class="config-row-hint">
              一条批注是边缘情况；三个人各自指出同一处有问题，是语料的系统性缺陷。
            </span>
          </div>
          <t-switch :value="cfg.gap_report_enabled" @change="(v) => patch('gap_report_enabled', v)" />
        </div>

        <div class="config-row">
          <div class="config-row-text">
            <span class="config-row-label">缺口阈值</span>
            <span class="config-row-hint">0 表示用系统默认（3 条）。</span>
          </div>
          <t-input-number :value="cfg.gap_report_threshold" :min="0" :max="50" style="width: 140px"
            @change="(v) => patch('gap_report_threshold', Number(v) || 0)" />
        </div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { DEFAULT_DOC_NOTE_CONFIG, type DocNoteConfig, type DocNoteKind } from '@/api/knowledge-base'

/**
 * 批注功能开关面板。
 *
 * 自带中文文案，不走全局 i18n —— 与同一区块里的「需人工审核后发布」保持一致，
 * 也避免与开发机上另一处正在改语言包的会话互相踩。
 */
const props = defineProps<{ modelValue?: DocNoteConfig }>()
const emit = defineEmits<{ (e: 'update:modelValue', v: DocNoteConfig): void }>()

const DEFAULTS = DEFAULT_DOC_NOTE_CONFIG

const cfg = computed<DocNoteConfig>(() => ({ ...DEFAULTS, ...(props.modelValue || {}) }))

/**
 * 改一项就整体回传。
 *
 * 传整个对象而不是单字段：后端存的是一个 JSON 列，前端每次提交完整快照，
 * 少传一项就等于把它关掉。
 */
function patch<K extends keyof DocNoteConfig>(key: K, value: DocNoteConfig[K]) {
  emit('update:modelValue', { ...cfg.value, [key]: value })
}
</script>

<style scoped>
.doc-note-config {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.config-group {
  border: 1px solid var(--td-component-border);
  border-radius: var(--td-radius-medium);
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.config-group-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.config-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}

.config-row-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: 1;
  min-width: 0;
}

.config-row-label {
  font-size: 13px;
  color: var(--td-text-color-primary);
}

.config-row-hint {
  font-size: 12px;
  color: var(--td-text-color-placeholder);
  line-height: 1.5;
}

.config-checks {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  justify-content: flex-end;
  max-width: 420px;
}

.config-radio {
  justify-content: flex-end;
  flex-shrink: 0;
}
</style>
