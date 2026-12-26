<div align="center">

<img src="./docs/public/logo_small.png" alt="清羽分享" width="112" />

# 清羽分享

### 轻量、安全、可自托管的文件与文本中转站

像取快递一样取文件：上传即得口令，对方输入口令即可取件。

[![Release](https://img.shields.io/github/v/release/qingyu-org/Share?style=flat-square&color=111111)](https://github.com/qingyu-org/Share/releases/latest)
[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Container](https://img.shields.io/badge/GHCR-qingyu--org%2Fshare-111111?style=flat-square&logo=github)](https://github.com/qingyu-org/Share/pkgs/container/share)
[![License](https://img.shields.io/github/license/qingyu-org/Share?style=flat-square&color=111111)](./LICENSE)

[在线实例](https://share.liushen.fun)　·　[使用文档](https://fcb-docs.aiuo.net/)　·　[English](./readme_en.md)

<br />

<img src="./.github/images/readme/banner_zh.webp" alt="清羽分享" width="100%" />

</div>

## ✨ 为什么选择清羽分享

<table>
<tr>
<td width="33%" valign="top"><b>多用户与统一控制台</b><br /><sub>管理员与普通用户共用一套响应式控制台；站点登录支持用户名 / 邮箱 + 密码，支持 OAuth、邮箱验证码与配额策略。</sub></td>
<td width="33%" valign="top"><b>文件内容去重</b><br /><sub>相同文件通过 SHA-256 与 <code>ref_cnt</code> 复用同一份存储对象，删除或过期仅解除引用，最后一份引用消失才清理物理文件。</sub></td>
<td width="33%" valign="top"><b>灵活上传</b><br /><sub>文件、文本、拖拽、粘贴、批量上传、分片续传与预签名直传 / 代理上传，按场景自动选择最合适的链路。</sub></td>
</tr>
<tr>
<td width="33%" valign="top"><b>按需失效</b><br /><sub>按天、小时、分钟或取件次数保存，限时模式默认有限取件次数；禁止永久分享，到期与次数耗尽自动清理，后台任务支持失败重试。</sub></td>
<td width="33%" valign="top"><b>数据自主</b><br /><sub>本地磁盘、S3、WebDAV、OneDrive 与 OpenDAL 多后端；可选接入 Redis 加速限流与公开配置缓存，故障时自动回落单机内存。</sub></td>
<td width="33%" valign="top"><b>安全可控</b><br /><sub>scrypt 密码哈希、JWT 会话轮换、CSRF 同源校验、逐用户权限隔离、防越权校验、限流与完整审计日志。</sub></td>
</tr>
</table>

## 🚀 一条命令开始

```bash
docker run -d --restart unless-stopped \
  -p 12345:12345 \
  -v ./data:/app/data \
  -e APP_ENV=production \
  -e LOG_LEVEL=warning \
  --log-opt max-size=10m \
  --log-opt max-file=3 \
  --name qingyu-share \
  ghcr.io/qingyu-org/share:2.22.0 # x-release-please-version
```

打开 `http://localhost:12345` 完成首次初始化。生产环境建议固定版本号；`latest` 始终指向最新正式版。

也可以直接使用仓库自带的 Compose：

```bash
docker compose up -d
```

## 🧭 首次使用：初始化与管理员账号

清羽分享**没有内置默认账号或密码**，第一次启动后由你自行完成初始化：

1. 打开 `http://localhost:12345/setup`
2. 设置站点名称、管理员账号（默认 `admin`）与管理员密码（至少 8 位）
3. 初始化完成后自动前往登录页，使用刚设置的管理员账号登录

- **统一控制台**：`/console/`，管理员与普通用户共用；管理员可在左上角「管理 / 用户」切换按钮往返管理界面与用户界面，两边各自记住停留页面
- **主站登录**：`/` 的登录页同样支持用户名 / 邮箱 + 密码，普通用户登录后即可使用上传等登录功能
- **普通用户**：由管理员在「用户管理」中创建，或开启注册后自行注册
- **忘记管理员密码**：停止服务后在拥有数据目录权限的主机执行 `./qingyu-share reset-admin-password`，按提示交互式输入新密码即可重置并轮换会话密钥，不会丢失账号、分享与配置；Docker 部署可执行：

```bash
docker compose stop qingyu-share
docker compose run --rm --no-deps qingyu-share reset-admin-password
```

> 升级或迁移前请先完整备份 `data/` 目录；SQLite 数据库会在启动时自动完成兼容迁移。

## 🐳 Docker 与部署

- **多阶段构建**：Node 阶段拉取并编译唯一的 2024 主题（含多用户登录、CAPTCHA 与纸质手绘风格补丁及清羽分享品牌图标）；Go 阶段编译单二进制；运行时基于 Debian slim，仅保留二进制、静态资源与 OpenDAL 原生库所需的 glibc。
- **数据目录**：`/app/data` 保存 `filecodebox.db`、上传文件等（ip2region IPv4/IPv6 数据库已内置于二进制）；升级时只替换镜像并保留数据卷。
- **单进程运行**：请保持 `WORKERS=1`，进程内限流与配置写锁不跨进程共享。
- **反向代理**：设置 `FORWARDED_ALLOW_IPS` 为代理网段，并在后台「站点配置 → 站点外观 → 站点公开地址」填写外部域名，确保日志归属地与 OAuth 回调地址正确。
- **健康检查**：镜像与 Compose 均内置 `GET /health` 健康检查，初始化前也返回 200。
- **自建镜像**：`docker build -t qingyu-share:local .`，然后把 `docker-compose.yml` 的 `image` 改为 `qingyu-share:local` 或直接使用 `build: .`。

常用环境变量：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `PORT` | `12345` | 服务监听端口 |
| `HOST` | `0.0.0.0` | 服务监听地址 |
| `APP_ENV` | `production` | 运行环境 |
| `WORKERS` | `1` | 保持单 worker |
| `LOG_LEVEL` | `warning` | 日志级别 |
| `ACCESS_LOG` | `false` | 是否输出逐请求访问日志 |
| `FORWARDED_ALLOW_IPS` | 空 | 信任的反向代理网段 |
| `APP_BASE_DIR` | 自动探测 | 静态资源与数据根目录 |
| `DB_PATH` | `<数据目录>/filecodebox.db` | SQLite 数据库路径 |
| `OPENDAL_CACHE_DIR` | `/tmp/opendal-go` | OpenDAL 原生库缓存目录 |
| `REDIS_URL` | 空 | 可选 Redis 地址（`redis://` 或 `rediss://`）；填写后默认启用，也可在「系统概览」配置 |
| `REDIS_ENABLED` | 跟随 `REDIS_URL` | 显式开启 / 关闭 Redis（`1/0`） |
| `REDIS_PREFIX` | `qingyu:share:` | 限流与缓存键统一前缀 |
| `REDIS_TIMEOUT_SECONDS` | `2` | Redis 连接与健康检查超时（1-30 秒）；业务调用最多等待 1 秒即回落单机内存 |

## 💻 本地预览与开发

本地直接运行需要 Go 1.26 或更高版本：

```bash
go build -o qingyu-share ./cmd/qingyu-share
./qingyu-share serve
```

- Windows：`go build -o qingyu-share.exe ./cmd/qingyu-share` 后运行 `.\qingyu-share.exe serve`
- 初始化页：`http://127.0.0.1:12345/setup`
- 控制台：`http://127.0.0.1:12345/console/`
- 仓库不包含 `themes/` 构建产物，因此从源码运行时公开首页 `/` 需要先准备主题；`/console/` 控制台可直接使用
- 需要完整主站时请使用 Docker（构建阶段自动编译主题），或将 [清羽分享](https://github.com/qingyu-org/Share) 的构建产物放入 `themes/2024/`

## 🧩 核心能力

### 分享与取件

- 文件与文本统一分享，支持拖拽、粘贴、批量、分片上传与断点续传
- 始终可用的代理下载与预签名直传；下载支持 `HEAD` 探测且不会误耗取件次数或配额
- 支持按时间或取件次数过期（禁止 `forever` 与超大次数），到期/耗尽自动清理
- 相同文件自动去重：新分享复用已有存储对象，独立维护口令、名称与失效策略

### 账户与管理

- 用户名 / 邮箱 + 密码登录、邮箱验证码、OAuth2 第三方登录与账号绑定；邮箱认证开关在 SMTP 未测试成功前默认关闭并锁定
- 个人空间（普通用户与管理员均可使用）：仅展示当前账号负责的上传、下载、持有文件与操作记录；用户账号永久有效，支持每日 / 累计流量与次数、专项配额、文件续期（密码复验 + 存储时间硬上限，续期后刷新硬上限）
- 管理后台：四组菜单（运营概览：概览数据、系统配置、用户管理、文件管理；日志审计：系统日志、存取日志、保存策略；站点配置：站点外观、存储策略、地理解析；登录验证：验证策略、邮件服务、三方接入、人机验证、访问控制、IP黑名单）。存取日志可按文件状态快捷下载；站点外观合并站点信息、公开页外观、公告与 SEO、页脚链接和自定义 CSS / JS
- 管理员可配置默认过期方式 / 数值、单次分享有效期、存储文件时间硬上限（默认 60 天）、文件续期默认天数、未完成上传保留时长、请求频率限制、Cookie 有效期与 IP 自动拉黑阈值等默认策略
- 管理员可开启或关闭游客上传、取件登录验证与用户注册，兼容单管理员到多用户的平滑过渡
- 所有管理接口均要求管理员身份；用户侧接口按登录身份隔离数据，防止水平与垂直越权

### 存储与 AI

- **存储后端**：本地目录、S3、WebDAV、OneDrive、OpenDAL（S3 / GCS / Azure Blob 等）
- **可选 Redis**：可通过部署环境变量或后台「系统概览」开启，用于分布式限流与公开配置缓存；未启用或连接失败时自动回落单机内存，不阻塞登录、上传、下载与取件
- **MCP**：支持 Streamable HTTP，提供 `share_text` 与 `share_file` 工具；默认无需 Token，也可要求管理员 Token
- **审计与防护**：上传、下载、登录、文件续期、IP 拉黑等操作记录 IP、归属地、文件名称与大小，默认保留 90 天（可在「日志审计 → 保存策略」调整，超出自动分批清理）；「存取日志」汇总存储与取件记录并提供有效文件快捷下载；重复失败自动临时拉黑对应 IP，可在后台维护黑名单

## 📦 从旧版 清羽分享 迁移

- 直接使用原 `data/` 目录启动新镜像，SQLite 数据库会原地补齐历史迁移列、规范化旧配置键并保留账号、分享、日志和配置
- 旧版上传文件目录结构与主题资源保持兼容；已有分享口令、下载与过期策略继续生效
- 新版新增的 `ref_cnt` 与文件哈希字段会随迁移自动添加，旧文件默认按单引用处理
- 建议在迁移前停止旧容器并完整备份 `data/` 目录

## 🖼️ 界面一览

<table>
<tr>
<td width="50%"><img src="./.github/images/readme/send.webp" alt="文件发送页面" /></td>
<td width="50%"><img src="./.github/images/readme/dashboard.webp" alt="管理控制台" /></td>
</tr>
</table>

<table>
<tr>
<td width="33%"><img src="./.github/images/readme/login.webp" alt="登录页面" /></td>
<td width="33%"><img src="./.github/images/readme/files.webp" alt="文件管理" /></td>
<td width="33%"><img src="./.github/images/readme/settings.webp" alt="系统设置" /></td>
</tr>
</table>

<div align="center">

`Go`　`Vue 3`　`SQLite`　`Docker`　`OpenDAL`　`S3`　`WebDAV`　`OneDrive`　`Dark Mode`

</div>

## 📚 继续了解

- [快速开始](https://fcb-docs.aiuo.net/guide/getting-started) · 部署、初始化与升级
- [账户与权限](https://fcb-docs.aiuo.net/guide/account) · 管理员与普通用户
- [存储配置](https://fcb-docs.aiuo.net/guide/storage) · 本地与对象存储
- [安全设置](https://fcb-docs.aiuo.net/guide/security) · 限流、会话与访问保护
- [MCP 接入](https://fcb-docs.aiuo.net/guide/mcp) · AI 客户端接入指南
- [API 文档](https://fcb-docs.aiuo.net/api/) · 上传、取件与管理接口
- [前端源码](https://github.com/qingyu-org/Share) · 2024 主题

## 🤝 参与项目

欢迎 [提交 Issue](https://github.com/qingyu-org/Share/issues/new/choose) 或 Pull Request。项目基于 [LGPL-3.0](./LICENSE) 发布。

## ⚠️ 免责声明

本项目仅供合法的文件与文本分享场景使用。请勿上传、存储或传播违法、侵权或未经授权的内容；使用者应自行承担部署、数据合规与内容管理责任。

<div align="center">

**如果清羽分享对你有帮助，欢迎点亮一个 Star。**

</div>
