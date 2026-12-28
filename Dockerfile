# syntax=docker/dockerfile:1.7

ARG VERSION=dev
ARG APP_VERSION=
ARG VCS_REF=unknown
ARG FRONTEND_2024_REF=3dbc857b43d6b43d7a5d57a6e4dfed45ae310bb2

# 第一阶段：构建前端主题
# 前端产物与 CPU 架构无关，使用原生构建平台避免在 QEMU 中运行 Node/pnpm。
FROM --platform=$BUILDPLATFORM node:24-alpine AS frontend-builder

ARG FRONTEND_2024_REF
ARG VERSION=dev
ARG VCS_REF=unknown

RUN apk add --no-cache git python3 make g++

# 固定 pnpm 版本，不依赖 Node 镜像附带的 Corepack。
RUN npm install --global pnpm@9.15.9

WORKDIR /build

# 克隆并构建固定版本的 2024 主题；应用多用户登录补丁（用户名 + 密码）。
COPY scripts/theme-2024-login.patch /build/theme-2024-login.patch
COPY scripts/theme-2024-console.patch /build/theme-2024-console.patch
COPY scripts/theme-2024-home.patch /build/theme-2024-home.patch
COPY scripts/theme-2024-captcha.patch /build/theme-2024-captcha.patch
COPY scripts/theme-2024-theme-toggle.patch /build/theme-2024-theme-toggle.patch
COPY scripts/theme-2024-polish.patch /build/theme-2024-polish.patch
COPY scripts/theme-2024-top-actions.patch /build/theme-2024-top-actions.patch
COPY scripts/theme-2024-explain.patch /build/theme-2024-explain.patch
COPY scripts/theme-2024-notice-html.patch /build/theme-2024-notice-html.patch
COPY scripts/theme-2024-captcha-preflight.patch /build/theme-2024-captcha-preflight.patch
COPY scripts/rebrand-theme.py /build/rebrand-theme.py
COPY console/favicon.png /build/theme-logo.png
RUN git clone --filter=blob:none --no-checkout https://github.com/vastsa/FileCodeBoxFronted.git /build/fronted-2024 && \
    cd /build/fronted-2024 && \
    git fetch --depth 1 origin "${FRONTEND_2024_REF}" && \
    git checkout --detach FETCH_HEAD && \
    git apply --check /build/theme-2024-login.patch && \
    git apply /build/theme-2024-login.patch && \
    git apply --check /build/theme-2024-console.patch && \
    git apply /build/theme-2024-console.patch && \
    git apply --check /build/theme-2024-home.patch && \
    git apply /build/theme-2024-home.patch && \
    git apply --check /build/theme-2024-captcha.patch && \
    git apply /build/theme-2024-captcha.patch && \
    git apply --check /build/theme-2024-theme-toggle.patch && \
    git apply /build/theme-2024-theme-toggle.patch && \
    git apply --check /build/theme-2024-polish.patch && \
    git apply /build/theme-2024-polish.patch && \
    git apply --check /build/theme-2024-top-actions.patch && \
    git apply /build/theme-2024-top-actions.patch && \
    git apply --check /build/theme-2024-explain.patch && \
    git apply /build/theme-2024-explain.patch && \
    git apply --check /build/theme-2024-notice-html.patch && \
    git apply /build/theme-2024-notice-html.patch && \
    git apply --check /build/theme-2024-captcha-preflight.patch && \
    git apply /build/theme-2024-captcha-preflight.patch && \
    pnpm install --frozen-lockfile --prod=false && \
    VITE_GIT_COMMIT="$(git rev-parse HEAD)" pnpm run build && \
    cp /build/theme-logo.png /build/FileCodeBox/themes/2024/assets/logo_small.png

RUN python3 /build/rebrand-theme.py --version "${VERSION}" --commit "${VCS_REF}" /build/FileCodeBox/themes/2024

# 第二阶段：编译 Go 后端
FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS backend-builder

ARG VERSION
ARG TARGETOS=linux
ARG TARGETARCH
ARG IP2REGION_CACHE_BUST=0

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY scripts/fetch-ip2region.sh /tmp/fetch-ip2region.sh
RUN echo "ip2region build ${IP2REGION_CACHE_BUST}" && \
    bash /tmp/fetch-ip2region.sh internal/ipdata/data

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="-s -w -X github.com/qingyu-org/Share/internal/version.Version=${VERSION}" \
    -o /out/qingyu-share ./cmd/qingyu-share

# 第三阶段：最终运行镜像
FROM debian:bookworm-slim

ARG VERSION=dev
ARG APP_VERSION=
ARG VCS_REF=unknown
ARG FRONTEND_2024_REF=3dbc857b43d6b43d7a5d57a6e4dfed45ae310bb2

LABEL org.opencontainers.image.title="QingyuShare" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.source="https://github.com/qingyu-org/Share" \
      org.opencontainers.image.qingyushare.frontend-2024-revision="${FRONTEND_2024_REF}"

# 时区、健康检查与 glibc（OpenDAL 预编译原生库依赖）运行时；
# 保留 root 运行以兼容存量数据卷与只读 NAS 挂载。
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata wget \
    && rm -rf /var/lib/apt/lists/* \
    && ln -sf /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
    && echo "Asia/Shanghai" > /etc/timezone

WORKDIR /app

COPY --from=backend-builder /out/qingyu-share /app/qingyu-share
COPY --from=frontend-builder /build/FileCodeBox/themes/2024 ./themes/2024
COPY console ./console
COPY VERSION ./VERSION

# 分支镜像传入带提交号的 APP_VERSION；正式镜像传入 VERSION 中的版本。
ENV HOST="0.0.0.0" \
    PORT=12345 \
    WORKERS=1 \
    APP_ENV="production" \
    LOG_LEVEL="warning" \
    ACCESS_LOG="false" \
    FORWARDED_ALLOW_IPS="" \
    TIMEOUT_KEEP_ALIVE=5 \
    APP_BASE_DIR="/app" \
    APP_VERSION="${APP_VERSION}" \
    OPENDAL_CACHE_DIR="/tmp/opendal-go"

EXPOSE 12345
VOLUME ["/app/data"]

# 存活探针：/health 在初始化前也会返回 200（带 initialized 字段）。
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD wget -q -O - "http://127.0.0.1:${PORT:-12345}/health" >/dev/null || exit 1

# 单进程运行：限流计数与配置写锁是进程内状态，SQLite 部署保持 WORKERS=1。
# ENTRYPOINT 只放可执行文件，默认子命令放到 CMD，便于
# `docker compose run file-code-box reset-admin-password` 覆盖为恢复命令。
ENTRYPOINT ["/app/qingyu-share"]
CMD ["serve"]
