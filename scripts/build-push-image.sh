#!/usr/bin/env bash
#
# 在本机（如 Apple Silicon Mac）构建 dujiao-next 全栈镜像并推送到 Docker Hub（或 ghcr.io），
# 供内存不足、无法自行编译的服务器直接 docker pull 部署。
#
# 用法：
#   scripts/build-push-image.sh -u <Docker Hub用户名> [-t 版本号] [-p 平台] [-n 镜像名] [-r 仓库] [--no-latest]
#
# 也可用环境变量代替参数：DOCKER_USER、IMAGE_TAG、IMAGE_PLATFORM、IMAGE_NAME、IMAGE_REGISTRY。
# 需要先安装并启动 Docker Desktop，并执行过一次 `docker login`。
#
# 兼容 macOS 自带的 bash 3.2：不要使用关联数组、${var,,} 等 bash 4 语法。

set -Eeuo pipefail

usage() {
  cat <<'EOF'
用法：scripts/build-push-image.sh -u <Docker Hub用户名> [选项]

选项：
  -u, --user <name>        Docker Hub 用户名（或 ghcr.io 时的 GitHub 用户名）（环境变量 DOCKER_USER）
  -t, --tag <tag>          镜像版本号，默认 v1.0.0-custom.<年月日时分>（环境变量 IMAGE_TAG）
  -p, --platform <list>    目标平台，默认 linux/amd64；ARM 服务器用 linux/arm64（环境变量 IMAGE_PLATFORM）
  -n, --name <name>        镜像名，默认 dujiao-next（环境变量 IMAGE_NAME）
  -r, --registry <host>    镜像仓库，默认 docker.io（Docker Hub），也可填 ghcr.io（环境变量 IMAGE_REGISTRY）
      --no-latest          不同时打 latest 标签
  -h, --help               显示帮助

服务器架构：在服务器上运行 `uname -m`，x86_64 → linux/amd64，aarch64 → linux/arm64。
EOF
}

die() {
  printf '错误：%s\n' "$*" >&2
  exit 1
}

to_lower() {
  printf '%s' "$1" | tr '[:upper:]' '[:lower:]'
}

DOCKER_USER="${DOCKER_USER:-}"
IMAGE_TAG="${IMAGE_TAG:-}"
IMAGE_PLATFORM="${IMAGE_PLATFORM:-linux/amd64}"
IMAGE_NAME="${IMAGE_NAME:-dujiao-next}"
IMAGE_REGISTRY="${IMAGE_REGISTRY:-docker.io}"
TAG_LATEST=1

need_value() {
  [[ $# -ge 2 && -n "$2" ]] || die "参数 $1 需要一个值"
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -u | --user)
      need_value "$@"
      DOCKER_USER=$2
      shift 2
      ;;
    -t | --tag)
      need_value "$@"
      IMAGE_TAG=$2
      shift 2
      ;;
    -p | --platform)
      need_value "$@"
      IMAGE_PLATFORM=$2
      shift 2
      ;;
    -n | --name)
      need_value "$@"
      IMAGE_NAME=$2
      shift 2
      ;;
    -r | --registry)
      need_value "$@"
      IMAGE_REGISTRY=$2
      shift 2
      ;;
    --no-latest)
      TAG_LATEST=0
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      usage >&2
      die "未知参数：$1"
      ;;
  esac
done

[[ -n "$DOCKER_USER" ]] || {
  usage >&2
  die "请用 -u 指定 Docker Hub 用户名，或设置环境变量 DOCKER_USER"
}

# 镜像路径必须全小写
DOCKER_USER=$(to_lower "$DOCKER_USER")
IMAGE_NAME=$(to_lower "$IMAGE_NAME")
IMAGE_REGISTRY=$(to_lower "$IMAGE_REGISTRY")
[[ "$DOCKER_USER" =~ ^[a-z0-9]([a-z0-9_-]*[a-z0-9])?$ ]] || die "用户名不合法：$DOCKER_USER"
[[ "$IMAGE_NAME" =~ ^[a-z0-9]+([._-][a-z0-9]+)*$ ]] || die "镜像名不合法：$IMAGE_NAME"
[[ "$IMAGE_REGISTRY" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]+)?$ ]] || die "仓库地址不合法：$IMAGE_REGISTRY"

if [[ -z "$IMAGE_TAG" ]]; then
  IMAGE_TAG="v1.0.0-custom.$(date +%Y%m%d%H%M)"
fi
[[ "$IMAGE_TAG" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$ ]] || die "版本号不合法：$IMAGE_TAG"
[[ "$IMAGE_TAG" != "latest" ]] || die "版本号不要用 latest，latest 会自动附带"
[[ "$IMAGE_PLATFORM" =~ ^linux/[a-z0-9]+(/v[0-9]+)?(,linux/[a-z0-9]+(/v[0-9]+)?)*$ ]] \
  || die "平台格式不合法：$IMAGE_PLATFORM（例：linux/amd64 或 linux/amd64,linux/arm64）"

# Docker Hub 的镜像写成 user/name 即可；其他仓库要带上仓库地址前缀
if [[ "$IMAGE_REGISTRY" == "docker.io" || "$IMAGE_REGISTRY" == "index.docker.io" ]]; then
  IMAGE_REPO="${DOCKER_USER}/${IMAGE_NAME}"
  LOGIN_CMD="docker login -u ${DOCKER_USER}"
  TOKEN_HINT="Docker Hub 的 Personal access token，权限选 Read & Write"
else
  IMAGE_REPO="${IMAGE_REGISTRY}/${DOCKER_USER}/${IMAGE_NAME}"
  LOGIN_CMD="docker login ${IMAGE_REGISTRY} -u ${DOCKER_USER}"
  TOKEN_HINT="需要有推送权限的 Token"
fi

# Docker Desktop 安装的 docker 可能不在非交互 shell 的 PATH 里
PATH="${PATH}:/usr/local/bin:/opt/homebrew/bin:/Applications/Docker.app/Contents/Resources/bin"
command -v docker > /dev/null 2>&1 || die "找不到 docker，请先安装 Docker Desktop 并启动"
docker info > /dev/null 2>&1 || die "Docker 没有运行，请先打开 Docker Desktop，等左下角显示 Engine running"
docker buildx version > /dev/null 2>&1 || die "当前 Docker 不支持 buildx，请升级 Docker"

REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
[[ -f "${REPO_ROOT}/Dockerfile" ]] || die "在 ${REPO_ROOT} 找不到 Dockerfile"

TAG_ARGS="-t ${IMAGE_REPO}:${IMAGE_TAG}"
if [[ "$TAG_LATEST" -eq 1 ]]; then
  TAG_ARGS="${TAG_ARGS} -t ${IMAGE_REPO}:latest"
fi

# 多平台一次推送需要 docker-container 驱动；单平台用默认 builder 即可
BUILDER_ARGS=""
if [[ "$IMAGE_PLATFORM" == *,* ]]; then
  if ! docker buildx inspect dujiao-multiarch > /dev/null 2>&1; then
    printf '创建多平台 builder：dujiao-multiarch\n'
    docker buildx create --name dujiao-multiarch --driver docker-container > /dev/null
  fi
  BUILDER_ARGS="--builder dujiao-multiarch"
fi

printf '仓库目录：%s\n' "$REPO_ROOT"
printf '目标平台：%s\n' "$IMAGE_PLATFORM"
printf '推送镜像：%s:%s' "$IMAGE_REPO" "$IMAGE_TAG"
if [[ "$TAG_LATEST" -eq 1 ]]; then
  printf '（以及 :latest）'
fi
printf '\n\n'

# TAG_ARGS / BUILDER_ARGS 只含已校验的字符，按空格拆分是有意为之
# shellcheck disable=SC2086
docker buildx build \
  $BUILDER_ARGS \
  --platform "$IMAGE_PLATFORM" \
  --build-arg "APP_VERSION=${IMAGE_TAG}" \
  $TAG_ARGS \
  --push \
  "$REPO_ROOT" \
  || die "构建或推送失败。若提示 denied / unauthorized，请先执行：${LOGIN_CMD}（${TOKEN_HINT}）"

cat <<EOF

推送完成：${IMAGE_REPO}:${IMAGE_TAG}

服务器上部署（先备份 db、uploads、config.yml）：
  ${LOGIN_CMD}        # 镜像为私有时需要，只读 Token 即可
  docker pull ${IMAGE_REPO}:${IMAGE_TAG}
  # docker compose：把 image 改为 ${IMAGE_REPO}:${IMAGE_TAG}，再执行
  docker compose up -d
EOF
