#!/bin/sh
# CI 构建脚本：构建并推送本项目镜像到内网 registry
#
# 由 .woodpecker/build.yml（NAS 构建机）与 .woodpecker/release.yml（发布兜底）共用。
#
# 环境变量：
#   REG               registry 前缀，默认 100.108.142.49:5000
#   TAG               推送的版本 tag，默认 ${CI_COMMIT_SHA}
#   REPOS_TO_BUILD    只构建这几个仓库（空格分隔）；不设则按下面的规则全跑
#   CI_PIPELINE_FILES 本次提交变更的文件（JSON 数组），用于按需构建（可选）
#   USE_MIRROR        是否使用国内镜像源，默认 1
#
# 镜像源策略：
#   国内镜像源有同步延迟（上游刚发版时可能还没同步上），会让构建直接失败。
#   所以：先用镜像源构建，失败就自动去掉镜像参数、用官方源重试一次
#   （官方源慢，但一定准）。
#
# 注意：所有镜像必须是 linux/amd64 —— 构建机本身是 x86_64，docker build 默认即 amd64。
set -e

REG=${REG:-100.108.142.49:5000}
TAG=${TAG:-${CI_COMMIT_SHA}}
USE_MIRROR=${USE_MIRROR:-1}

# 国内镜像源：NAS 直连官方源极慢（实测 deb.debian.org 35KB/s，一个 apt 包要一分钟；
# pypi / npmjs / static.rust-lang.org 同理）。全部做成可覆盖的变量。
# ⚠️ npm/pip 必须是**完整 URL**（带 https://），只给域名会报 ERR_INVALID_URL。
APK_MIRROR_ARG=${APK_MIRROR_ARG:-mirrors.ustc.edu.cn}          # app（历史命名）
APT_MIRROR=${APT_MIRROR:-mirrors.ustc.edu.cn}                  # docreader / odl / sandbox
NPM_MIRROR_ARG=${NPM_MIRROR_ARG:-https://registry.npmmirror.com}
RUSTUP_MIRROR_ARG=${RUSTUP_MIRROR_ARG:-mirrors.aliyun.com}
CARGO_MIRROR_ARG=${CARGO_MIRROR_ARG:-sparse+https://rsproxy.cn/index/}
PIP_INDEX_URL=${PIP_INDEX_URL:-https://mirrors.aliyun.com/pypi/simple/}
UV_INDEX_URL=${UV_INDEX_URL:-https://mirrors.aliyun.com/pypi/simple/}

# CI_PIPELINE_FILES 是 JSON 数组：["a/b.go","c/d.ts"]
# 去掉括号与引号后按空格/逗号拆成逐个文件
CHANGED=$(echo "${CI_PIPELINE_FILES:-}" | tr -d '[]"' | tr ',' ' ')

# 只在文件列表非空时才做裁剪；拿不到变更列表就全部构建（宁可多构建，不要漏构建）
changed_prefix() {
  [ -n "$CHANGED" ] || return 0
  for f in $CHANGED; do
    case "$f" in "$1"*) return 0 ;; esac
  done
  return 1
}

changed_file() {
  [ -n "$CHANGED" ] || return 0
  for f in $CHANGED; do
    if [ "$f" = "$1" ]; then return 0; fi
  done
  return 1
}

# ── 镜像参数（USE_MIRROR=0 时为空，即用官方源）────────────────
M_APP=""
M_UI=""
M_DOC=""
M_ODL=""
M_SANDBOX=""
if [ "$USE_MIRROR" = "1" ]; then
  M_APP="--build-arg APK_MIRROR_ARG=$APK_MIRROR_ARG --build-arg NPM_MIRROR_ARG=$NPM_MIRROR_ARG --build-arg RUSTUP_MIRROR_ARG=$RUSTUP_MIRROR_ARG --build-arg CARGO_MIRROR_ARG=$CARGO_MIRROR_ARG --build-arg UV_INDEX_URL_ARG=$UV_INDEX_URL"
  M_UI="--build-arg NPM_REGISTRY=$NPM_MIRROR_ARG"
  M_DOC="--build-arg APT_MIRROR=$APT_MIRROR --build-arg PIP_INDEX_URL=$PIP_INDEX_URL --build-arg UV_INDEX_URL=$UV_INDEX_URL"
  M_ODL="--build-arg APT_MIRROR=$APT_MIRROR"
  M_SANDBOX="--build-arg APT_MIRROR=$APT_MIRROR --build-arg NPM_REGISTRY=$NPM_MIRROR_ARG"
fi

# 推送镜像：同时打 <tag> 与 latest 两个标签
push() {
  repo=$1
  echo "--- 推送 $repo"
  docker push "$REG/$repo:$TAG"
  docker push "$REG/$repo:latest"
}

build_app() {
  echo "=== 构建 wechatopenai/weknora-app ==="
  if ! docker build \
      --build-arg GOPROXY_ARG="${GOPROXY_ARG:-https://goproxy.cn,direct}" \
      $M_APP \
      -t "$REG/wechatopenai/weknora-app:$TAG" \
      -t "$REG/wechatopenai/weknora-app:latest" \
      -f docker/Dockerfile.app .; then
    echo "!!! 构建失败：可能是国内镜像源未同步，去掉镜像参数用官方源重试一次"
    # ⚠️ 只清 M_APP（app 自己的镜像参数），不要动全局 USE_MIRROR ——
    #    否则后面几个镜像的 apt 也会退回官方源，白白再等一小时
    M_APP=""
    docker build \
      --build-arg GOPROXY_ARG="${GOPROXY_ARG:-https://goproxy.cn,direct}" \
      -t "$REG/wechatopenai/weknora-app:$TAG" \
      -t "$REG/wechatopenai/weknora-app:latest" \
      -f docker/Dockerfile.app .
  fi
  push wechatopenai/weknora-app
}

build_ui() {
  echo "=== 构建 wechatopenai/weknora-ui ==="
  if ! docker build \
      $M_UI \
      -t "$REG/wechatopenai/weknora-ui:$TAG" \
      -t "$REG/wechatopenai/weknora-ui:latest" \
      frontend/; then
    echo "!!! 构建失败：可能是国内镜像源未同步，去掉镜像参数用官方源重试一次"
    docker build \
      -t "$REG/wechatopenai/weknora-ui:$TAG" \
      -t "$REG/wechatopenai/weknora-ui:latest" \
      frontend/
  fi
  push wechatopenai/weknora-ui
}

build_docreader() {
  echo "=== 构建 wechatopenai/weknora-docreader ==="
  if ! docker build \
      $M_DOC \
      -t "$REG/wechatopenai/weknora-docreader:$TAG" \
      -t "$REG/wechatopenai/weknora-docreader:latest" \
      -f docker/Dockerfile.docreader .; then
    echo "!!! 构建失败：可能是国内镜像源未同步，去掉镜像参数用官方源重试一次"
    docker build \
      -t "$REG/wechatopenai/weknora-docreader:$TAG" \
      -t "$REG/wechatopenai/weknora-docreader:latest" \
      -f docker/Dockerfile.docreader .
  fi
  push wechatopenai/weknora-docreader
}

build_sandbox() {
  echo "=== 构建 wechatopenai/weknora-sandbox ==="
  if ! docker build \
      $M_SANDBOX \
      -t "$REG/wechatopenai/weknora-sandbox:$TAG" \
      -t "$REG/wechatopenai/weknora-sandbox:latest" \
      -f docker/Dockerfile.sandbox .; then
    echo "!!! 构建失败：可能是国内镜像源未同步，去掉镜像参数用官方源重试一次"
    docker build \
      -t "$REG/wechatopenai/weknora-sandbox:$TAG" \
      -t "$REG/wechatopenai/weknora-sandbox:latest" \
      -f docker/Dockerfile.sandbox .
  fi
  push wechatopenai/weknora-sandbox
}

build_mcp() {
  echo "=== 构建 weknora-mcp ==="
  docker build \
    -t "$REG/weknora-mcp:$TAG" \
    -t "$REG/weknora-mcp:latest" \
    mcp-server/
  push weknora-mcp
}

build_odl_hybrid() {
  echo "=== 构建 weknora-odl-hybrid ==="
  if ! docker build \
      $M_ODL \
      -t "$REG/weknora-odl-hybrid:$TAG" \
      -t "$REG/weknora-odl-hybrid:latest" \
      -f docker/Dockerfile.odl-hybrid .; then
    echo "!!! 构建失败：可能是国内镜像源未同步，去掉镜像参数用官方源重试一次"
    docker build \
      -t "$REG/weknora-odl-hybrid:$TAG" \
      -t "$REG/weknora-odl-hybrid:latest" \
      -f docker/Dockerfile.odl-hybrid .
  fi
  push weknora-odl-hybrid
  # 生产两台机器的 compose 用的是 :local 标签（不是 :latest），
  # CI 必须同步推 :local，否则发布永远更新不到线上这个容器。
  docker tag "$REG/weknora-odl-hybrid:$TAG" "$REG/weknora-odl-hybrid:local"
  docker push "$REG/weknora-odl-hybrid:local"
}

echo "REG=$REG  TAG=$TAG  USE_MIRROR=$USE_MIRROR"
echo "变更文件=${CHANGED:-<未提供，全部构建>}"

# REPOS_TO_BUILD：指定只构建这几个仓库（发布脚本复用 NAS 产物时用得上）
# 未指定时按「核心镜像每次构建 + 低频镜像按变更文件裁剪」执行
want() {
  if [ -n "$REPOS_TO_BUILD" ]; then
    for r in $REPOS_TO_BUILD; do
      [ "$r" = "$1" ] && return 0
    done
    return 1
  fi
  return 0
}

# explicit：REPOS_TO_BUILD 里**点名的仓库无视路径裁剪**，一律要构建。
#
# 为什么必须这样：发布时生产机的 .env 被钉在 commit SHA 上，
# `compose pull` 会按 SHA 拉**每一个** compose 里引用的镜像。
# 只要少一个镜像的该 SHA tag，那台机器的 pull 就失败、整台发布失败。
# 所以「本次没改这个仓库的源码」不能作为「不构建它」的理由 ——
# 复用旧代码可以，但必须把旧代码重新打成这个 SHA 的镜像。
explicit() { [ -n "$REPOS_TO_BUILD" ] && want "$1"; }

# retag_from_latest：把 registry 里的 :latest 重打成当前的 $TAG 推上去。
#
# 为什么必须有这一步（2026-11-20 实测踩到）：
#   低频镜像（docreader / sandbox / mcp）按路径裁剪跳过 → registry 里
#   **没有这个 commit SHA 的镜像**。而发布时生产机的 .env 钉在 commit SHA 上，
#   `compose pull` 会按 SHA 拉每一个 compose 引用的镜像 —— 少一个就整台发布失败。
#   ci-release.sh 因此会退回「补建」，在 ECS 上从零构建这三个镜像 → 构建失败，
#   整条发布流水线挂掉（2026-11-20 的 v0.8.5 就是这样失败的）。
#
# 前提：本次变更文件列表里没有该仓库的相关路径 —— 即该仓库源码与 :latest
# 代表的代码一致（:latest 是上一次构建/发布推的那份）。所以「复用旧代码」
# 是安全的，只是必须把这个 SHA 的镜像补上。
retag_from_latest() {
  repo="$1"
  if docker pull "$REG/$repo:latest" >/dev/null 2>&1; then
    docker tag "$REG/$repo:latest" "$REG/$repo:$TAG"
    docker push "$REG/$repo:$TAG" >/dev/null
    echo "--- $repo：源码未变更，用 :latest 重打 $TAG（复用旧代码，补齐 SHA 镜像）"
    return 0
  fi
  echo "!!! $repo 没有可复用的 :latest —— 该仓库本次必须真正构建"
  return 1
}

# 核心镜像：每次都构建
if want wechatopenai/weknora-app; then build_app; fi
if want wechatopenai/weknora-ui; then build_ui; fi

# 低频镜像：只在相关源码变更时构建（装依赖很慢，日常提交不必等）
if want wechatopenai/weknora-docreader \
   && { explicit wechatopenai/weknora-docreader \
        || changed_prefix "docreader/" || changed_file "docker/Dockerfile.docreader"; }; then
  build_docreader
elif want wechatopenai/weknora-docreader; then
  retag_from_latest wechatopenai/weknora-docreader || build_docreader
fi

if want wechatopenai/weknora-sandbox \
   && { explicit wechatopenai/weknora-sandbox \
        || changed_file "docker/Dockerfile.sandbox" \
        || changed_file "scripts/build_browserskill.sh" \
        || changed_file "scripts/browserskill-release.json"; }; then
  build_sandbox
elif want wechatopenai/weknora-sandbox; then
  retag_from_latest wechatopenai/weknora-sandbox || build_sandbox
fi

if want weknora-mcp && { explicit weknora-mcp || changed_prefix "mcp-server/"; }; then
  build_mcp
elif want weknora-mcp; then
  retag_from_latest weknora-mcp || build_mcp
fi

# ⚠️ weknora-odl-hybrid 故意**不自动构建**：
#    registry 里的 :local（6.8GB 完整版，带 OCR 依赖）就是生产机正在跑的那一份
#    （digest 完全一致），CI 再构建一遍既慢（要下 torch/cudnn）又可能覆盖成
#    一个和线上不一致的镜像。以后要更新 :local，从生产机推一份上去即可：
#      docker push 100.108.142.49:5000/weknora-odl-hybrid:local
#    需要自建时手动跑：sh scripts/ci-build.sh（把 want 的判断去掉）
if [ "${BUILD_ODL_HYBRID:-0}" = "1" ]; then
  if want weknora-odl-hybrid; then build_odl_hybrid; fi
else
  echo "--- 跳过 weknora-odl-hybrid（registry 的 :local 由生产端推送维护，CI 不自动构建）"
fi

echo ""
echo "=== 构建完成 ==="
