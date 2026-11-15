import { get, post, del } from '@/utils/request'

// 登录入口登记（开发机 WeKnora 登录页挂哪些生产机的 Casdoor）。
//
// 为什么要有这个接口：provider 列表原先只能靠 env（OIDC_AUTH_PROVIDERS_JSON），
// 加一台生产机 = 改 env + 手改 JSON + 重启后端。走这个接口登记后，
// **保存即生效** —— 登录页下次请求就多一个按钮。

export interface OIDCProviderRecord {
  /** 内部标识：登录页按钮的 key，也是路径直达 /<id>/login 的一节 */
  id: string
  /** 登录页按钮上的文案 */
  display_name: string
  /** 这台机器的 Casdoor 地址，如 http://36.213.66.254:3012 */
  issuer_url: string
  /** Casdoor 应用的 client_id */
  client_id: string
  /** 新建时必填；编辑时留空 = 保持原值（后端不会回显密钥） */
  client_secret?: string
  /** 是否已配置密钥（后端不回显密钥本身，只给这个标记） */
  has_secret?: boolean
  /** 机器号，如 43410253 */
  machine?: string
  /** 机构名，如 顶师堂·教育 */
  org?: string
  /** 备注：Casdoor 应用名、回调地址约定等 */
  note?: string
  /**
   * 来源：registry = 本页面登记的（可增删改）；env = 环境变量配的（不可删除，
   * 编辑等于「登记接管」，需要重新填一次 client_secret —— 密钥不会回显）。
   */
  source?: 'registry' | 'env'
}

export const listOIDCProviders = (): Promise<OIDCProviderRecord[]> =>
  get('/api/v1/auth/oidc/registry')

export const upsertOIDCProvider = (data: Partial<OIDCProviderRecord>): Promise<OIDCProviderRecord> =>
  post('/api/v1/auth/oidc/registry', data)

export const deleteOIDCProvider = (id: string): Promise<{ deleted: string }> =>
  del(`/api/v1/auth/oidc/registry/${id}`)
