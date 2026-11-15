# 登录入口登记（开发机多 Casdoor）

> 开发机 WeKnora 的登录页同时挂**多个生产机的 Casdoor**，用户点哪个组织的账号，
> 就经那台生产机的 Casdoor 认证完回到**开发机**。
> **新增一台部署了 WeKnora 的生产机，必须登记。**
>
> **登记入口：WeKnora 页面** → `http://localhost:5015/platform/oidc-providers`
> （系统管理员可见）。增删改**保存即生效**，不用改 env、不用重启后端。
> 这份 README 只作**台账与操作规程**，不替代页面。
>
> 落盘文件：`data/oidc_providers.json`（0600，已 gitignore —— 里面有 client_secret）。

## 一、当前登记（2026-11-15 实测）

| 生产机 | 机构 | Casdoor | 开发机入口用的应用 | client_id | 回调地址 | 生产 UI |
|--------|------|---------|--------------------|-----------|----------|---------|
| 434（36.213.66.254） | 顶师堂·教育 | `http://36.213.66.254:3012` | 「开发机for：43410253：weknora」 | `6652addd1eecb053980a` | `localhost:5015` / `127.0.0.1:5015` / `localhost:5016` | 3015 |
| 457（36.212.140.68） | 中科矩·企业信息化 | `http://36.212.140.68:3012` | 「开发环境：weknora」 | `6afaa316e54e775f5152` | `localhost:5015` | 3015 |
| 881（36.140.179.34） | 兆云·教育信息化 | `http://36.140.179.34:3012` | 「生产机：weknora知识库」（**生产应用兼用**，已追加开发机回调） | `70404d353ca3fd4331d7` | 生产 3015/3016 + `localhost:5015` / `127.0.0.1:5015` | 3015 |

各机 Casdoor 里的**生产应用**（只给生产用，回调是公网地址，不要用于开发机）：

| 生产机 | 生产应用 client_id |
|--------|-------------------|
| 434 | `yafiqg2udblos57q`（回调只有公网 3015/3016） |
| 457 | `56b8c58e288dc7fdb6fa`（回调 3015/3016） |
| 881 | `70404d353ca3fd4331d7`（同开发机入口，见上表） |

> **client_secret 不在这张表里、也不入 git** —— 它在 `deploy/profiles/multiprov.local.env`
> （该文件被 .gitignore 排除：`deploy/profiles/*.local.env`）。

## 二、每台生产机上，Casdoor 的应用怎么登记

两种做法，**任选其一**（推荐第一种，与 434/457 一致）：

1. **建一个专用的「开发机 WeKnora」应用**
   - 名字按惯例：`开发机for：<机器号>：weknora`
   - `redirect_uris` 追加：`http://localhost:5015/api/v1/auth/oidc/callback`
     （开发机前端 5015；后端 5016 若是直连回调再加 `http://localhost:5016/api/v1/auth/oidc/callback`）
   - 生产应用**不动** —— 生产用户不该被弹到开发机
2. **复用生产应用、追加开发机回调**（881 现在的做法）
   - `redirect_uris` 里加上 `localhost:5015` / `127.0.0.1:5015`
   - 生产用户的回调地址不变，行为不变

## 三、新增一台生产机（照着做）

1. 在那台机器的 Casdoor 里登记应用（见上节）
2. 查它的 client_id：
   ```bash
   # casdoor-db 容器名各机不同（casdoor-db-1 / casdoor-db），
   # POSTGRES_USER 也不同（434=postgres，457/881=root）
   ssh root@<机器> "docker inspect casdoor-db-1 --format '{{range .Config.Env}}{{println .}}{{end}}' | grep POSTGRES_USER"
   cat q.sql | ssh root@<机器> "docker exec -i casdoor-db-1 psql -U <user> -d casdoor -f -"
   # q.sql: select name, client_id, redirect_uris from application where name ilike '%weknora%';
   ```
3. 在**开发机 WeKnora 的「登录入口登记」页面**新增一条（推荐路径，**不用改 env、不用重启**）：
   - 打开 `http://localhost:5015/platform/oidc-providers`（需系统管理员账号）
   - 点「新增入口」填：标识 / 按钮文案 / Casdoor 地址 / client_id / client_secret / 机器号 / 机构 / 备注
   - 保存后**登录页即刻多一个按钮**（刷新登录页可见）
   - 落盘位置：`data/oidc_providers.json`（0600，**已 gitignore** —— 里面有 client_secret）
   - `id` 用**短 ascii**（会进 URL 路径 `/<id>/login`）
   - 页面会同时列出**来自 env** 的入口（source=env）：那几条不可删除；
     编辑等于「登记接管」，需要重填一次 client_secret（env 里的密钥不回显也读不出来）
4. （老办法，仍可用）改 `deploy/profiles/multiprov.local.env` 的 `OIDC_AUTH_PROVIDERS_JSON`：
   ```bash
   {"id":"<短id>","display_name":"<机构>账号（<机器> 生产机）",
    "issuer_url":"http://<casdoor>:3012","client_id":"<client_id>","client_secret":"<secret>"}
   ```
   - `id` 用**短 ascii**（会进 URL 路径 `/<id>/login`）
   - `display_name` 是登录页按钮文案
   - `client_secret` 只写在这个 `.local.env`（不入 git）
   - 改完要**重启后端**才生效（页面登记则不用）
5. 在**这台机器的 compose** 里把 frontend 的镜像变量与 backend 拆开（否则改前端会连后端一起动）：
   ```yaml
   # frontend：独立 FRONTEND_VERSION
   image: .../weknora-ui:${FRONTEND_VERSION:-${WEKNORA_VERSION:-latest}}
   # app：仍跟 WEKNORA_VERSION
   image: .../weknora-app:${WEKNORA_VERSION:-latest}
   ```
   并在 `.env` 里写 `FRONTEND_VERSION=<完整 sha>`
6. 验证（开发机应多出一个按钮，生产机**不应**多）：
   ```bash
   curl -s http://127.0.0.1:5016/api/v1/auth/oidc/config | python3 -m json.tool
   # provider 数 = 机器台数 + 0（本机是独立按钮，不在 providers 里）
   ```

## 四、登录页的入口构成（别搞混）

| 入口 | 形态 | 去向 |
|------|------|------|
| 本机账号 | 按钮「本地账号登录（开发机）」 | 开发机 WeKnora 自己（用户名密码，不走 OIDC） |
| 每个生产机 | 一个 OIDC 按钮 | 该机 Casdoor 的「开发机 WeKnora」应用 → 认证后回到**开发机** |
| 路径直达 | `http://localhost:5015/<id>/login` | 跳过按钮，直接跳对应 IdP |

**生产机 WeKnora 的登录页只有它自己的那一个按钮**（接的是远程 WeKnora），
不显示开发机入口，也不显示「本地账号登录」——
后者由 `import.meta.env.DEV` 门控，生产是构建产物（该值为 false）。

## 五、坑

1. **profile 里的 JSON 必须单引号包裹** —— profile 是被 shell `source` 的，
   双引号被剥掉 → JSON 非法 → **静默回落成单 IdP**（页面看着像没生效）。
2. **provider 给了自己的 `issuer_url` 就不继承别家的端点与密钥**（代码里已处理）：
   继承来的 discovery/secret 会把请求发到别家 Casdoor，换 token 报 `invalid_client`。
3. **457/881 的 Casdoor DB 角色是 `root`，434 是 `postgres`**；
   881 的 Casdoor 是 allinone 镜像，DB 容器名也可能不同。
4. **bind mount 绑的是 inode 不是路径**：替换宿主目录会让容器继续看旧 inode ——
   要么**原地覆盖目录内容**，要么 `docker compose up -d --force-recreate` 重新绑定。
5. **生产 frontend 若有 bind mount 挂宿主 dist**，光换镜像没用，得同步宿主目录内容。
