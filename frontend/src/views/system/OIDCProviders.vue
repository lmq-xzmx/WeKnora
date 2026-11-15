<template>
  <div class="oidc-registry">
    <header class="section-header">
      <h2>登录入口登记</h2>
      <p class="section-description">
        登记「哪些生产机的 Casdoor 可以登录到本机」——每登记一条，本机登录页就多一个按钮，
        点它会跳到那台生产机的 Casdoor 认证，认证完回到本机。
        <strong>保存即生效</strong>，不用改 env、不用重启。
        <br />
        表里列的是**本机当前生效的全部入口**：标「页面登记」的可以增删改；
        标「环境变量」的来自 env，不可删除（要停用请改 profile 的 env 后重启后端），
        编辑它等于「登记接管」，需要重填一次 client_secret（密钥不会回显）。
      </p>
    </header>

    <t-alert theme="info" class="registry-hint">
      <template #operation>
        <t-button size="small" variant="outline" @click="openCreate">
          <template #icon><t-icon name="add" /></template>
          新增入口
        </t-button>
      </template>
      新增前先在那台机器的 Casdoor 里登记好应用，并把
      <code>http://localhost:5015/api/v1/auth/oidc/callback</code>
      加进它的 redirect_uris（生产应用不要动）。
    </t-alert>

    <div v-if="loading" class="registry-state">
      <t-loading size="small" />
      <span>读取中…</span>
    </div>

    <div v-else-if="records.length === 0" class="registry-state registry-state--empty">
      <span>还没有登记任何入口 —— 登录页现在只有默认那一个按钮。</span>
      <t-button size="small" variant="outline" @click="openCreate">
        <template #icon><t-icon name="add" /></template>
        新增入口
      </t-button>
    </div>

    <div v-else class="registry-table-wrap">
      <table class="registry-table">
        <thead>
          <tr>
            <th>按钮文案</th>
            <th>标识</th>
            <th>机构 / 机器</th>
            <th>Casdoor 地址</th>
            <th>client_id</th>
            <th>密钥</th>
            <th>来源</th>
            <th class="registry-table__actions-heading">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="rec in records" :key="rec.id">
            <td>
              <span class="registry-display-name">{{ rec.display_name }}</span>
              <span v-if="rec.note" class="registry-note">{{ rec.note }}</span>
            </td>
            <td><code class="registry-code">{{ rec.id }}</code></td>
            <td>
              <span v-if="rec.org">{{ rec.org }}</span>
              <span v-if="rec.machine" class="registry-machine">{{ rec.machine }}</span>
            </td>
            <td><code class="registry-code">{{ rec.issuer_url }}</code></td>
            <td><code class="registry-code">{{ rec.client_id }}</code></td>
            <td>
              <t-tag v-if="rec.has_secret" theme="success" size="small" variant="light">
                已配置
              </t-tag>
              <t-tag v-else theme="warning" size="small" variant="light">未配置</t-tag>
            </td>
            <td>
              <t-tag v-if="isEnv(rec)" theme="default" size="small" variant="light">
                环境变量
              </t-tag>
              <t-tag v-else theme="primary" size="small" variant="light">页面登记</t-tag>
            </td>
            <td class="registry-table__actions">
              <t-button size="small" variant="outline" @click="openEdit(rec)">编辑</t-button>
              <t-popconfirm
                v-if="!isEnv(rec)"
                content="取消这条登记？登录页上对应的按钮会立刻消失。"
                @confirm="remove(rec)"
              >
                <t-button size="small" variant="outline" theme="danger">取消登记</t-button>
              </t-popconfirm>
              <t-tooltip
                v-else
                content="这条来自环境变量，不能在这里删除 —— 要停用请改 profile 的 env 后重启后端"
              >
                <t-button size="small" variant="outline" theme="danger" disabled>取消登记</t-button>
              </t-tooltip>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- 新增 / 编辑 -->
    <t-dialog
      v-model:visible="dialogVisible"
      :header="editing ? '编辑入口' : '新增入口'"
      :confirm-btn="{ content: '保存', loading: saving }"
      :cancel-btn="{ content: '取消' }"
      @confirm="save"
    >
      <t-form label-align="top" class="registry-form">
        <t-form-item label="按钮文案（登录页上显示的文字）" required>
          <t-input v-model="form.display_name" placeholder="例：中科矩账号（457 生产机）" />
        </t-form-item>
        <t-form-item
          label="标识（内部用；也是路径直达 /<标识>/login 的一节，只能小写字母数字与横线）"
          required
        >
          <t-input v-model="form.id" placeholder="例：zkju" :disabled="editing" />
        </t-form-item>
        <t-form-item label="机构">
          <t-input v-model="form.org" placeholder="例：中科矩·企业信息化" />
        </t-form-item>
        <t-form-item label="机器号">
          <t-input v-model="form.machine" placeholder="例：45732375" />
        </t-form-item>
        <t-form-item label="Casdoor 地址" required>
          <t-input v-model="form.issuer_url" placeholder="例：http://36.213.66.254:3012" />
        </t-form-item>
        <t-form-item label="client_id（Casdoor 应用的 client_id）" required>
          <t-input v-model="form.client_id" placeholder="例：6652addd1eecb053980a" />
        </t-form-item>
        <t-form-item
          :label="secretLabel"
          :required="takingOverEnv()"
          :help="secretHelp"
        >
          <t-input
            v-model="form.client_secret"
            type="password"
            :placeholder="secretPlaceholder"
          />
        </t-form-item>
        <t-form-item label="备注（Casdoor 应用名、回调地址约定等）">
          <t-input v-model="form.note" placeholder="例：应用「开发机for：43410253：weknora」" />
        </t-form-item>
      </t-form>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import {
  deleteOIDCProvider,
  listOIDCProviders,
  upsertOIDCProvider,
  type OIDCProviderRecord,
} from '@/api/oidc-registry'

const records = ref<OIDCProviderRecord[]>([])
const loading = ref(false)
const saving = ref(false)
const dialogVisible = ref(false)
const editing = ref<OIDCProviderRecord | null>(null)

const emptyForm = () => ({
  id: '',
  display_name: '',
  org: '',
  machine: '',
  issuer_url: '',
  client_id: '',
  client_secret: '',
  note: ''
})

const form = reactive(emptyForm())

// 来自环境变量的入口：不可删除，编辑等于「登记接管」——
// 环境变量里的密钥读不出来（不会回显），所以接管时必须重新填一次。
const isEnv = (rec: OIDCProviderRecord) => rec.source !== 'registry'

// 编辑中的条目是不是「接管 env 条目」
const takingOverEnv = () => editing.value !== null && isEnv(editing.value)

const secretLabel = computed(() => {
  if (takingOverEnv()) return 'client_secret（接管这条环境变量入口，必须重填）'
  return editing.value ? 'client_secret（留空 = 保持原值）' : 'client_secret'
})

const secretHelp = computed(() => {
  if (takingOverEnv()) {
    return '环境变量里的密钥不会回显也读不出来，接管成页面登记项时必须重新填一次 Casdoor 应用的 client_secret。'
  }
  return ''
})

const secretPlaceholder = computed(() => {
  if (takingOverEnv()) return 'Casdoor 应用的 client_secret'
  return editing.value ? '留空表示不改' : 'Casdoor 应用的 client_secret'
})

const load = async () => {
  loading.value = true
  try {
    const list = await listOIDCProviders()
    records.value = Array.isArray(list) ? list : []
  } catch (error: any) {
    MessagePlugin.error(error?.message || '读取登录入口登记失败')
  } finally {
    loading.value = false
  }
}

const openCreate = () => {
  editing.value = null
  Object.assign(form, emptyForm())
  dialogVisible.value = true
}

const openEdit = (rec: OIDCProviderRecord) => {
  editing.value = rec
  Object.assign(form, emptyForm(), {
    id: rec.id,
    display_name: rec.display_name,
    org: rec.org || '',
    machine: rec.machine || '',
    issuer_url: rec.issuer_url,
    client_id: rec.client_id,
    // 密钥不回显 —— 留空表示保持原值
    client_secret: '',
    note: rec.note || ''
  })
  dialogVisible.value = true
}

const save = async () => {
  if (!form.id || !form.display_name || !form.issuer_url || !form.client_id) {
    MessagePlugin.warning('按钮文案、标识、Casdoor 地址、client_id 都要填')
    return
  }
  if (takingOverEnv() && !form.client_secret) {
    MessagePlugin.warning('接管环境变量里的入口时必须重填 client_secret（密钥不回显）')
    return
  }
  saving.value = true
  try {
    await upsertOIDCProvider({
      id: form.id,
      display_name: form.display_name,
      org: form.org,
      machine: form.machine,
      issuer_url: form.issuer_url,
      client_id: form.client_id,
      // 编辑时留空 → 后端保持原密钥；新建时必填
      client_secret: form.client_secret,
      note: form.note
    })
    MessagePlugin.success('已保存 —— 登录页即刻生效（刷新登录页即可看到新按钮）')
    dialogVisible.value = false
    await load()
  } catch (error: any) {
    MessagePlugin.error(error?.message || '保存失败')
  } finally {
    saving.value = false
  }
}

const remove = async (rec: OIDCProviderRecord) => {
  try {
    await deleteOIDCProvider(rec.id)
    MessagePlugin.success(`已取消登记：${rec.display_name}`)
    await load()
  } catch (error: any) {
    MessagePlugin.error(error?.message || '取消登记失败')
  }
}

onMounted(load)
</script>

<style scoped>
.oidc-registry {
  padding: 20px 24px;
  overflow: auto;
}

.section-header h2 {
  margin: 0 0 6px;
  font-size: 18px;
}

.section-description {
  margin: 0 0 16px;
  color: var(--td-text-color-secondary, #666);
  font-size: 13px;
  line-height: 1.7;
}

.registry-hint {
  margin-bottom: 16px;
}

.registry-hint code,
.registry-code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  background: var(--td-bg-color-secondary, #f3f3f3);
  padding: 1px 5px;
  border-radius: 3px;
}

.registry-state {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 32px;
  color: var(--td-text-color-secondary, #666);
  justify-content: center;
}

.registry-state--empty {
  flex-direction: column;
}

.registry-table-wrap {
  overflow-x: auto;
}

.registry-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}

.registry-table th,
.registry-table td {
  text-align: left;
  padding: 9px 12px;
  border-bottom: 1px solid var(--td-component-border, #e7e7e7);
  vertical-align: top;
}

.registry-table th {
  color: var(--td-text-color-secondary, #666);
  font-weight: 500;
  white-space: nowrap;
}

.registry-table__actions {
  white-space: nowrap;
}

.registry-table__actions .t-button {
  margin-right: 6px;
}

.registry-display-name {
  display: block;
  font-weight: 500;
}

.registry-note {
  display: block;
  color: var(--td-text-color-secondary, #888);
  font-size: 12px;
  margin-top: 2px;
}

.registry-machine {
  display: block;
  color: var(--td-text-color-secondary, #888);
  font-size: 12px;
}

.registry-form {
  padding-top: 8px;
}
</style>
