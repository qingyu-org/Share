<div align="center">

<img src="./docs/public/logo_small.png" alt="FileCodeBox" width="96" />

# FileCodeBox

### 像取快递一样取文件

一个轻量、现代的自托管文件分享工具。无需注册，上传后获得口令，对方输入即可取件。

[在线演示](https://share.lanol.cn)　·　[使用文档](https://fcb-docs.aiuo.net/)　·　[English](./readme_en.md)

[![Release](https://img.shields.io/github/v/release/qingyu-org/Share?style=flat-square&color=111111)](https://github.com/qingyu-org/Share/releases/latest)
[![Container](https://img.shields.io/badge/GHCR-qingyu--org%2Fshare-111111?style=flat-square&logo=github)](https://github.com/qingyu-org/Share/pkgs/container/share)
[![Stars](https://img.shields.io/github/stars/qingyu-org/Share?style=flat-square&logo=github&color=111111)](https://github.com/qingyu-org/Share/stargazers)
[![License](https://img.shields.io/github/license/qingyu-org/Share?style=flat-square&color=111111)](./LICENSE)

<br />

<img src="./.github/images/readme/banner_zh.webp" alt="FileCodeBox" width="100%" />

</div>

## 一条命令开始

```bash
docker run -d --restart unless-stopped \
  -p 12345:12345 \
  -v ./data:/app/data \
  -e APP_ENV=production \
  -e LOG_LEVEL=warning \
  --log-opt max-size=10m \
  --log-opt max-file=3 \
  --name filecodebox \
  ghcr.io/qingyu-org/share:2.10.1 # x-release-please-version
```

访问 `http://localhost:12345`，完成首次初始化。生产环境建议固定版本号；`latest` 指向最新正式版。

## 首次使用：初始化与管理员账号

FileCodeBox **没有内置默认账号或密码**，第一次启动后需要自己初始化：

1. 打开 `http://localhost:12345/setup`
2. 设置管理员账号（默认 `admin`）、密码（至少 8 位）和站点名称
3. 初始化完成后进入控制台 `http://localhost:12345/console/`

登录时账号就是你初始化时设置的管理员账号（默认 `admin`），密码是刚设置的那个。

- 管理后台：`/console/`（旧入口 `/#/admin` 仍然兼容）
- 普通用户：由管理员在「用户管理」中创建，或开放注册后自行注册
- 忘记管理员密码：停止服务后在拥有数据目录权限的主机执行 `python -m apps.base.cli reset-admin-password`，按提示交互式输入新密码即可重置并轮换会话密钥，不会丢失账号、分享与配置；使用 Docker 时可执行 `docker compose stop file-code-box && docker compose run --rm --no-deps --entrypoint python file-code-box -m apps.base.cli reset-admin-password`
- 升级前请备份整个 `data/` 目录

## 本地预览（不使用 Docker）

仓库不包含 `themes/` 前端产物，因此本地直接运行时：

- `/console/` 控制台完整可用（登录、上传、用户管理、日志、设置等）
- 公开首页 `/` 需要主题文件，默认会返回 404

```bash
python -m venv .venv
# Windows
.venv\Scripts\activate
# macOS / Linux
# source .venv/bin/activate

pip install -r requirements.txt
python -m uvicorn main:app --host 127.0.0.1 --port 12345
```

然后打开：

- 初始化：`http://127.0.0.1:12345/setup`
- 后台：`http://127.0.0.1:12345/console/`

需要完整主站时用 Docker（构建时会编译主题），或把 [FileCodeBoxFronted](https://github.com/vastsa/FileCodeBoxFronted) 的构建产物放到 `themes/2024/`。推荐 Python 3.12；使用 `uv` 时可执行 `uv venv --python 3.12 && uv pip install -r requirements.txt`。

## Docker 说明

- 镜像分两阶段：Node 阶段从 GitHub 拉取并编译 2023/2024 主题，运行阶段只保留 Python 与静态产物，首次构建需要网络。
- 数据都在 `/app/data`：`filecodebox.db`、上传文件、`ip2region.xdb`。升级只换镜像并保留该卷即可。
- 保持 `WORKERS=1`：限流计数与配置写锁是进程内状态，多 worker 会放大限流阈值。
- 反向代理后部署：设置 `FORWARDED_ALLOW_IPS` 为代理网段，并在后台「认证与站点 → 站点公开地址」填写外部域名；否则日志/限流只能看到代理 IP，OAuth 回调地址也可能不正确。
- 健康检查：`GET /health`（初始化前也返回 200）。镜像与 `docker-compose.yml` 均内置健康检查，compose 另带代理变量。
- 使用 Compose：`docker compose up -d`，数据保存在 `fcb-data` 卷；改版本号只需修改 `docker-compose.yml` 里的 `image`。
- 使用本仓库代码自建镜像：`docker build -t filecodebox:local .`，再把 `docker-compose.yml` 的 `image` 改成 `filecodebox:local`，或直接写成 `build: .`。发布工作流会自动构建 `ghcr.io/<你的仓库>` 镜像。

## AI 客户端与 MCP

FileCodeBox 支持 **MCP Streamable HTTP**，可从兼容的 AI 客户端创建文本和文件分享。服务端点为 `http://<你的服务器地址>:12345/mcp`（本机部署可用 `http://localhost:12345/mcp`），默认无需 Token。工具包括 `share_text` 和 `share_file`。若关闭游客上传或启用 MCP Token 校验，客户端需配置 `Authorization: Bearer <管理员 Token>`。

详见 [MCP 接入指南](https://fcb-docs.aiuo.net/guide/mcp)。

## 账户与控制台

统一控制台位于 `/console/`，管理员与普通用户共用一套界面，管理员可在左上角切换「管理 / 用户」。

- **推荐策略**：登录后上传、游客免认证下载；可在管理后台随时调整。
- **用户中心**：每日流量/次数、持有文件、到期时间、一键续期、上传下载记录。
- **管理后台**：用户与配额、全站文件、访问日志、认证设置、OAuth2 服务商、ip2region IP 库。
- **认证方式**：用户名/密码、邮箱验证码、OAuth2/OIDC（可对接自有 SSO）。
- **审计**：上传/下载/登录/续期记录 IP、归属地、文件大小与名称，默认保留 30 天。

详见 [账户与权限](https://fcb-docs.aiuo.net/guide/account)。

## 简单，但足够强大

<table>
<tr>
<td width="33%" valign="top"><b>即传即取</b><br /><sub>文件与文本统一分享，支持拖拽、粘贴、批量与分片上传。</sub></td>
<td width="33%" valign="top"><b>按需失效</b><br /><sub>按时间、取件次数或永久保存，自动清理过期内容。</sub></td>
<td width="33%" valign="top"><b>数据自主</b><br /><sub>本地、S3、OneDrive、WebDAV 与 OpenDAL，数据留在自己的基础设施。</sub></td>
</tr>
</table>

## 从分享，到管理

<table>
<tr>
<td width="50%"><img src="./.github/images/readme/send.webp" alt="文件发送页面" /></td>
<td width="50%"><img src="./.github/images/readme/dashboard.webp" alt="管理仪表盘" /></td>
</tr>
</table>

<table>
<tr>
<td width="33%"><img src="./.github/images/readme/login.webp" alt="管理登录" /></td>
<td width="33%"><img src="./.github/images/readme/files.webp" alt="文件管理" /></td>
<td width="33%"><img src="./.github/images/readme/settings.webp" alt="系统设置" /></td>
</tr>
</table>

<div align="center">

`FastAPI`　`Vue 3`　`SQLite`　`Docker`　`S3`　`WebDAV`　`Dark Mode`

</div>

## 继续了解

- [快速开始](https://fcb-docs.aiuo.net/guide/getting-started) · 部署、初始化与升级
- [存储配置](https://fcb-docs.aiuo.net/guide/storage) · 本地与对象存储
- [安全设置](https://fcb-docs.aiuo.net/guide/security) · 限流、会话与访问保护
- [API 文档](https://fcb-docs.aiuo.net/api/) · 上传、取件与管理接口
- [前端源码](https://github.com/vastsa/FileCodeBoxFronted) · 当前 2024 主题

## 参与项目

欢迎 [提交 Issue](https://github.com/vastsa/FileCodeBox/issues/new/choose) 或 Pull Request。项目基于 [LGPL-3.0](./LICENSE) 发布。

## 免责声明

本项目仅供合法的文件与文本分享场景使用。请勿上传、存储或传播违法、侵权或未经授权的内容；使用者应自行承担部署、数据合规与内容管理责任。

<div align="center">

**如果 FileCodeBox 对你有帮助，欢迎点亮一个 Star。**

</div>
