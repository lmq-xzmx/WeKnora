# CI 链路运维笔记（Woodpecker）

> 2026-11-20 整理。全部内容都是**实测**出来的，不是推测。
> 配套：`.woodpecker/build.yml`（push main → 构建）、`.woodpecker/release.yml`（打 tag → 发布并部署）。

## 一、链路拓扑

```
Mac(arm64) --push gitea--> Gitea(:3000,NAS) --webhook--> Woodpecker server(:8000, NAS)
   ├─ build  (labels: platform=nas,builder=nas)  → NAS agent  → 构建推镜像（868G 大盘）
   └─ release(labels: platform=nas,builder=ecs)  → ECS agent(881) → 复用镜像打 latest → 部署三台生产机
```

- 两个 agent 的标签集合互不包含 → 路由确定，不会抢单。
- workflow 的 `labels` 必须是 **map 形式**（`platform: nas` / `builder: ecs`），裸值会 fatal。
- 一个文件里多个 `---` 分隔的 YAML **不会**被拆分 —— 每个工作流必须单独一个文件。
- `depends_on` 写的是**工作流名（文件名）**；依赖不存在的工作流会让整个工作流被静默丢弃。

## 二、两个把人卡住很久的坑（2026-11-20 定位）

### 坑 1：tag 流水线全挂，报错指向 plugin-git 拉不下来

```
Error response from daemon: Head "http://100.108.142.49:5000/v2/woodpeckerci/plugin-git/manifests/2.10.1": no basic auth credentials
```

同一批 pipeline 后面还会跟一条：

```
解析错误 linter release: (root) Additional property name is not allowed
```

**linter 那条是连带现象，不是 YAML schema 问题** —— clone 步骤挂了，流水线读不到工作流文件。
`release.yml` / `build.yml` 用 YAML 解析验证过，根级字段 `name/when/labels/steps` 完全合法，**不要去改 YAML**。

**真因**：registry 启用 Basic 认证后，`/root/.docker/config.json` 是**事后补进**宿主的，
而 **dockerd 启动时还没有它、也不会自动重读** → daemon 内存里没有凭据 → 拉步骤镜像必 401。
迷惑之处在于 `docker pull`（CLI）直接读文件所以成功，于是「手动拉成功、daemon 拉失败」。

**修法**：在 **agent 宿主**上把四个步骤镜像预拉进 daemon 缓存，并打上 Docker Hub 同名 tag，
步骤容器直接用本地镜像、不再触发 daemon 联网拉取：

```sh
for img in woodpeckerci/plugin-git:2.10.1 golang:1.21-alpine docker:cli alpine:3.20; do
  docker pull 100.108.142.49:5000/$img && docker tag 100.108.142.49:5000/$img $img
done
```

（881 的 ECS agent 已按此补齐；NAS agent 本机本来就有缓存。）
根治是重启 dockerd 让它重读凭据，但 881 内存只剩 0.7G，不建议。

### 坑 2：ECS agent 每 30 分钟掉线，pipeline 一直 pending

**现象**：`v0.8.5`/`v0.8.8` 之类的 tag 流水线长时间 `pending`，**重启一次 agent 就好了**。

**真因两层**：
1. 881 → NAS 的 gRPC（`100.108.142.49:19000`）走 **NAS 上 tailscale 容器的 userspace-networking NAT**，
   空闲连接被 **30 分钟**超时掐断。证据：Woodpecker server 日志里每 30 分钟整点
   （`:30:57` / `:00:57`）出现一条 `transport closed by client`；
   **对照组**：NAS 本机 agent（不经 tailscale）连续 13 天零断连。
2. 放大器：agent 的 `--retry-timeout` 默认 **2 分钟** —— 断线后只重连 2 分钟就放弃退出，
   所以**要人工重启 agent 才能接单**。

**修法**：重建 agent 容器时加两个环境变量：

```sh
-e WOODPECKER_KEEPALIVE_TIME=10m   # 默认 0 = 不发心跳 → NAT 掐断空闲连接
-e WOODPECKER_RETRY_TIMEOUT=0       # 默认 2m 后放弃 → 永远重连
```

两个参数都来自 `woodpecker-agent --help`（`WOODPECKER_` 前缀的环境变量）。

## 三、发布流程（当前唯一事实源）

```bash
# 1) 代码合入
git push gitea backport/prod-20261106:main     # → 触发 build.yml（只构建，不部署）

# 2) 等 build 成功，确认目标 commit 的镜像在 registry 里齐了
#    （五个仓库：app / ui / docreader / sandbox / weknora-mcp）

# 3) 打 tag 触发发布 + 部署
git tag -a v0.8.9 -m "release v0.8.9" <commit> && git push gitea v0.8.9
#    → release.yml：ECS agent 复用 NAS 产物打 latest → ci-deploy.sh 滚动更新三台
```

**三台生产机的版本钉方式各不相同（发版时注意）**：

| 机器 | compose | 版本钉 |
|---|---|---|
| 457 | v2 | `.env` 的 `WEKNORA_VERSION` 钉 commit SHA |
| 434 | v2 | `WEKNORA_VERSION` + `DOCREADER_VERSION` + `SANDBOX_VERSION` **三个各钉一个**（只改第一个会版本错配） |
| 881 | **只有 v1 `docker-compose`** | `WEKNORA_VERSION=latest`；换 `:latest` 后要 `--force-recreate` 才重建容器 |

**低频镜像的 SHA tag 补齐（2026-11-20 修）**：`docreader` / `sandbox` / `weknora-mcp` 按变更文件裁剪会被跳过
→ registry 里没有该 commit SHA 的镜像 → 发布时 `compose pull` 失败。
`scripts/ci-build.sh` 已改为：**跳过时用 `:latest` 重打当前 SHA 的镜像**（源码未变，内容一致）。

## 四、发布后自检

```bash
# 各台后端的 OIDC 入口配置
curl -s http://127.0.0.1:3016/api/v1/auth/oidc/config
# 各台前端
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:3015/
```
