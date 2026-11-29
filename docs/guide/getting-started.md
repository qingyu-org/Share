# 快速开始

## 简介

FileCodeBox 是一个简单高效的文件分享工具，支持文件临时中转、分享和管理。本指南将帮助您快速部署和使用 FileCodeBox。

## 特性

- 🚀 快速部署：支持 Docker 一键部署
- 🔒 安全可靠：文件访问需要提取码
- ⏱️ 时效控制：支持设置文件有效期
- 📊 下载限制：可限制文件下载次数
- 🖼️ 文件预览：支持图片、视频、音频等多种格式预览
- 📱 响应式设计：完美适配移动端和桌面端

## 部署方式

### Docker 部署（推荐）

#### 快速启动

```bash
docker run -d --restart unless-stopped \
  -p 12345:12345 \
  -v fcb-data:/app/data \
  -e APP_ENV=production \
  -e LOG_LEVEL=warning \
  --log-opt max-size=10m \
  --log-opt max-file=3 \
  --name filecodebox \
  ghcr.io/qingyu-org/share:latest
```

#### Docker Compose

```yml
version: "3"
services:
  file-code-box:
    image: ghcr.io/qingyu-org/share:latest
    volumes:
      - fcb-data:/app/data:rw
    restart: unless-stopped
    ports:
      - "12345:12345"
    environment:
      - APP_ENV=production
      - WORKERS=1
      - LOG_LEVEL=warning
      - ACCESS_LOG=false
      # 反向代理后面部署时改成代理网段，例如 172.16.0.0/12
      - FORWARDED_ALLOW_IPS=${FORWARDED_ALLOW_IPS:-}
    healthcheck:
      test: ["CMD", "python", "-c", "import urllib.request; urllib.request.urlopen('http://127.0.0.1:12345/health', timeout=3)"]
      interval: 30s
      timeout: 5s
      retries: 3
      start_period: 20s
    logging:
      driver: json-file
      options:
        max-size: "10m"
        max-file: "3"
volumes:
  fcb-data:
    external: false
```

#### 首次初始化与管理员账号

FileCodeBox 不提供默认账号或密码。第一次启动后：

1. 打开 `http://localhost:12345/setup`
2. 设置管理员账号（默认 `admin`）、密码（至少 8 位）与站点名称
3. 初始化完成后自动进入 `http://localhost:12345/console/`

登录账号是初始化时设置的管理员账号（默认 `admin`），密码是刚设置的那个。普通用户由管理员在「用户管理」中创建，或开放注册后自行注册。忘记密码没有内置找回，可删除 `data/filecodebox.db` 重新初始化（会丢失账号与分享记录）。

#### 环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `HOST` | `0.0.0.0` | 服务监听地址 |
| `PORT` | `12345` | 服务端口 |
| `WORKERS` | `1` | 工作进程数；SQLite 部署建议保持单进程 |
| `APP_ENV` | `production`（Docker） | 运行环境；生产环境默认关闭 HTTP 访问日志 |
| `LOG_LEVEL` | `warning`（Docker） | 日志级别：debug/info/warning/error |
| `ACCESS_LOG` | `false`（生产环境） | 是否启用 HTTP 访问日志；调试请求时可设为 `true` |
| `FORWARDED_ALLOW_IPS` | 空 | 信任哪些代理的 `X-Forwarded-*`；反向代理部署时填代理网段，否则日志与限流只能看到代理 IP |
| `TIMEOUT_KEEP_ALIVE` | `5` | HTTP Keep-Alive 空闲超时（秒）；前置反向代理后可调大以减少重复握手 |
| `MALLOC_TRIM_THRESHOLD_` | `65536` | glibc 归还空闲堆的阈值（字节）；降低大文件请求后的常驻内存（仅 glibc 镜像生效） |

生产环境默认只输出 warning、error 等关键日志，并限制 Docker 日志最多保留 3 个 10 MB 文件。

#### 自定义配置示例

```bash
docker run -d --restart=always \
  -p 12345:12345 \
  -v fcb-data:/app/data \
  -e WORKERS=1 \
  -e APP_ENV=production \
  -e LOG_LEVEL=warning \
  --name filecodebox \
  --log-opt max-size=10m \
  --log-opt max-file=3 \
  ghcr.io/qingyu-org/share:latest
```

### 配置反向代理（Nginx）

```nginx
location / {
    proxy_pass http://localhost:12345;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

::: tip 真实 IP 与 Cookie
- Docker 部署时把 `FORWARDED_ALLOW_IPS` 设为代理网段；非 Docker 部署可在后台「认证与站点」把代理地址加入 `trusted_proxies`。两者都用于让日志、限流和审计拿到真实客户端 IP。
- `X-Forwarded-Proto` 必须传递，HTTPS 下会话 Cookie 才会带上 `Secure`，OAuth 回调地址也依赖它（配置「站点公开地址」后以配置为准）。
:::

### 手动部署

推荐 Python 3.12。

1. 克隆项目
```bash
git clone https://github.com/vastsa/FileCodeBox.git
cd FileCodeBox
```

2. 安装依赖
```bash
python -m venv .venv
# Windows
.venv\Scripts\activate
# macOS / Linux
# source .venv/bin/activate
pip install -r requirements.txt
```

3. 启动服务
```bash
python -m uvicorn main:app --host 127.0.0.1 --port 12345
```

仓库不包含 `themes/` 构建产物：本地源码运行时 `/console/` 完全可用，公开首页 `/` 需要主题文件，Docker 构建会自动编译主题。


## 使用方法

1. 访问系统
   打开浏览器访问 `http://localhost:12345`

2. 上传文件
   - 点击上传按钮或拖拽文件到上传区域
   - 设置文件有效期和下载次数限制
   - 获取分享链接和提取码

3. 下载文件
   - 访问分享链接
   - 输入提取码
   - 下载文件

4. 后台管理
   - 首次访问 `http://localhost:12345/setup` 完成初始化（设置管理员密码）
   - 访问 `http://localhost:12345/console/`，账号用初始化时设置的（默认 `admin`）
   - 管理员可在左上角切换「管理 / 用户」；普通用户只能看到用户界面
   - 在「用户管理」创建用户，在「认证与站点」调整注册、配额与上传/下载策略

## 下一步

- [存储配置](/guide/storage) - 了解如何配置不同的存储方式
- [安全设置](/guide/security) - 了解如何增强系统安全性
- [API 文档](/api/) - 了解如何通过 API 集成
