# 配置说明

清羽分享 提供了丰富的配置选项。请优先通过管理面板修改，避免直接编辑数据库造成类型错误或安全配置失效。

## 配置方式

清羽分享 支持两种配置方式：

1. **控制台配置**（推荐）：访问 `/console/`，在管理后台「站点配置」「登录验证」「日志审计」「运营概览」中修改配置（可选的 Redis 缓存也在「运营概览 → 系统配置」配置，或通过部署环境变量设置）
2. **数据库配置**：配置存储在 `data/filecodebox.db` 数据库中

::: tip 提示
首次启动时使用内置默认配置。修改后的配置会保存到数据库，并立即应用到新请求。
:::

## 基础设置

### 站点信息

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `name` | string | `清羽分享` | 站点名称，显示在页面标题和导航栏 |
| `description` | string | `轻量、安全的文件与文本分享服务` | 站点描述，用于 SEO |
| `keywords` | string | `清羽分享, QingyuShare, 文件分享, 文件中转, 口令分享` | 站点关键词，用于 SEO |
| `server_host` | string | `0.0.0.0` | 服务监听地址 |
| `server_port` | int | `12345` | 服务监听端口 |
| `server_workers` | int | `1` | 工作进程数；SQLite 部署建议保持单进程 |

### 通知设置

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `notify_title` | string | `系统通知` | 通知标题 |
| `notify_content` | string | 欢迎信息 | 通知内容，支持 HTML |
| `page_explain` | string | 法律声明 | 公开取件页与发送页卡片底部的说明文字（支持换行，留空不显示） |
| `robots_text` | string | `User-agent: *\nDisallow: /` | robots.txt 内容 |

## 上传设置

### 文件上传限制

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `open_upload` | int | `1` | 是否开启上传功能（1=开启，0=关闭） |
| `upload_size` | int | `10485760` | 单文件最大上传大小（字节），默认 10MB |
| `enable_chunk` | int | `0` | 是否启用分片上传（1=启用，0=禁用） |
| `max_chunk_count` | int | `1000` | 单次分片上传最多分片数；0 表示不限制 |
| `max_chunk_size` | int | `16777216` | 单个分片大小上限（字节，默认 16MB）；0 表示不限制 |
| `max_concurrent_chunk_uploads` | int | `4` | 全局活跃分片请求并发上限；0 表示不限制 |
| `mcp_max_body_size` | int | `16777216` | MCP 请求体上限（字节，默认 16MB）；0 表示不额外限制（仍受 `upload_size` 推导值与 64MB 硬上限约束） |
| `allowed_file_types` | list | `["*"]` | 允许上传的扩展名；`*` 表示不限制 |
| `code_generate_type` | string | `"secret"` | 取件码类型：`secret` 为 5 位数字 + 大写字母，`number` 为 5 位纯数字；同时决定取件页输入校验与键盘是否提供字母切换 |

::: warning 注意
`upload_size` 的单位是字节。10MB = 10 * 1024 * 1024 = 10485760 字节
:::

### 上传频率限制

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `upload_minute` | int | `1` | 上传限制的时间窗口（分钟） |
| `upload_count` | int | `10` | 在时间窗口内允许的最大上传次数 |

例如：默认配置表示每 1 分钟内最多允许上传 10 次。

### 游客与登录用户额度

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `guest_daily_upload_bytes` | int | `0` | 游客每日上传流量上限（字节）；按来源 IP 统计，IPv6 按 /64 合并；0 表示不限制 |
| `guest_daily_upload_count` | int | `0` | 游客每日上传次数上限；0 表示不限制 |
| `guest_daily_download_bytes` | int | `0` | 游客每日下载流量上限（字节）；0 表示不限制 |
| `guest_daily_download_count` | int | `0` | 游客每日下载次数上限；0 表示不限制 |
| `default_daily_upload_bytes` | int | `0` | 登录用户默认每日上传流量上限（字节）；0 表示不限制 |
| `default_daily_upload_count` | int | `0` | 登录用户默认每日上传次数上限；0 表示不限制 |
| `default_daily_download_bytes` | int | `0` | 登录用户默认每日下载流量上限（字节）；0 表示不限制 |
| `default_daily_download_count` | int | `0` | 登录用户默认每日下载次数上限；0 表示不限制 |
| `default_download_bytes_limit` | int | `0` | 登录用户默认累计下载流量上限（字节）；0 表示不限制 |
| `default_storage_bytes_limit` | int | `0` | 登录用户默认存储空间上限（字节）；按当前持有文件计算；0 表示不限制 |

- 游客额度与登录用户默认额度可在「站点配置 → 额度策略」页面统一设置；登录用户可在「用户管理」中按账号覆盖。
- 每日用量按自然日（UTC+8）重置；管理员不受每日额度限制。

### 文件过期设置

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `expire_style` | list | `["day","hour","minute","count"]` | 可选的过期方式 |
| `default_expire_style` | string | `"day"` | 创建分享时默认选中的过期方式，必须属于 `expire_style` |
| `default_expire_value` | int | `1` | 创建分享时默认填入的有效期数值（1-100，仍受上限夹紧） |
| `max_save_seconds` | int | `604800` | 单次分享时间上限（秒），范围 1 小时到 30 天；限时分享的到期时间不能超过该值 |
| `storage_hard_days` | int | `60` | 存储文件时间硬上限（天，1-365）；文件自创建或续期起超过该天数自动清理，按次分享即使从未下载也会清理；不能小于 `max_save_seconds` 换算天数 |
| `max_expire_count` | int | `100` | 次数式分享的取件次数硬上限（1-100） |
| `default_download_limit` | int | `20` | 限时分享默认允许的最大取件次数（1-100） |
| `file_renew_days` | int | `7` | 用户续期自己分享时默认填入的天数（1-365，不能超过 `storage_hard_days`） |
| `chunk_expire_hours` | int | `24` | 预签名与未完成分片上传会话保留小时数（1-168） |

过期方式说明：
- `day` - 按天过期
- `hour` - 按小时过期
- `minute` - 按分钟过期
- `count` - 按取件次数过期；未达到次数时保留至 `storage_hard_days` 存储时间硬上限

文件续期：`self_renew_enabled` 开启后，用户可对仍有效的自有分享续期；单次续期天数只需不超过存储时间硬上限（`storage_hard_days`），不再有单独的续期窗口或冷却。续期成功后硬上限从续期时刻重新计算（续期时刻 + `storage_hard_days`），新的到期时间不会超过刷新后的硬上限，也不会重置已用取件次数。管理端快捷续期使用相同规则。

已移除 `forever`，所有新分享都有有限的到期时间与取件次数。

## 主题设置

### 主题选择

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `themes_select` | string | `themes/2024` | 当前使用的主题 |
| `themes_choices` | list | 见下方 | 可用主题列表 |

仅内置并支持 2024 纸质手绘主题，其他旧主题已移除：

```json
[
  {
    "name": "2024",
    "key": "themes/2024",
    "author": "Lan",
    "version": "1.0"
  }
]
```

### 界面样式

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `opacity` | float | `0.9` | 界面透明度（0-1） |
| `background` | string | `""` | 自定义背景图片 URL，为空则使用默认背景 |

## 管理员设置

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `admin_token` | string | 初始化页面设置 | 管理员登录密码（哈希存储） |
| `show_admin_addr` | int | `0` | 是否在首页显示管理入口（1=显示，0=隐藏） |
| `admin_session_expire` | int | `86400` | 管理员会话有效期（秒），1-7 个整天，默认 1 天；Cookie 绝对过期且不随访问续期 |

::: danger 安全警告
未初始化时会自动显示初始化页面。生产环境请在服务对外开放前完成初始化。
:::

## 安全设置

### 错误次数限制

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `error_minute` | int | `1` | 错误限制的时间窗口（分钟） |
| `error_count` | int | `10` | 在时间窗口内允许的最大错误次数 |
| `trusted_proxies` | list | `[]` | 可信反向代理 IP；用于安全解析客户端地址 |

此外还可在控制台配置 `login_count` / `login_minute`、`upload_count` / `upload_minute`，以及 IP 自动拉黑阈值 `ip_blacklist_enabled`、`ip_blacklist_threshold`、`ip_blacklist_window_minutes`、`ip_blacklist_duration_minutes`。

## 站点外观与页脚

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `custom_css` | string | `""` | 自定义 CSS（不超过 256 KB），以 `/site/custom.css?v=<hash>` 在控制台与公开页 `<head>` 中、主题样式后加载 |
| `custom_js` | string | `""` | 自定义 JS（不超过 256 KB），以 `/site/custom.js?v=<hash>` 通过 `defer` 在页面脚本后加载 |
| `icp_number` | string | `""` | 自定义备案号（不超过 120 字），填写后显示在公开页页脚并链接至工信部备案查询 |
| `gongan_number` | string | `""` | 自定义公网安备（不超过 120 字），自动提取数字编号并链接至公安备案查询 |
| `personal_homepage_url` | string | `""` | 个人主页 URL，仅支持 `http(s)` 完整地址；留空不显示 |
| `personal_blog_url` | string | `""` | 个人博客 URL，仅支持 `http(s)` 完整地址；留空不显示 |

- 页脚四项均可独立留空；全部留空时公开页不渲染页脚。页脚直接由服务端写入公开页 HTML，不产生额外请求。
- 自定义 CSS / JS 使用内容哈希作为版本号：版本匹配时返回长期 `immutable` 缓存，页面 HTML 保持 `no-cache` 以立即指向新版本；未带版本或版本不匹配时返回 `no-cache`，并支持 `ETag` / `304`。
- 仅配置自定义 CSS 时控制台 CSP 才放宽 `style-src` / `font-src` 到 `https:`；`script-src` / `connect-src` 始终同源，不随自定义 JS 放宽。请只粘贴可信代码。
- 安全恢复模式：访问 `/console/?safe=1`（或 `?safe=true`）可跳过自定义 CSS / JS 加载，使用现有管理员账号登录后清空「站点外观」配置。
- 控制台与公开页默认使用系统字体栈，不内置或引用外部网络字体；自定义字体可通过 `custom_css` 的 `@font-face` 设置并覆盖 `--font-body` / `--font-display`（控制台）或 `--p-font-body` / `--p-font-display`（公开页）。`<head>` 提前加载的是样式表，远程字体仍受 `font-display` 控制，必要时使用 `font-display: block` 并预加载字体。

## 日志与可选 Redis

### 日志保留

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `log_retention_days` | int | `90` | 审计日志保留天数（1-3650）；超出保留期的日志由后台任务每小时自动分批清理，可在「日志审计 → 保存策略」调整并立即触发一次清理 |

### Redis 缓存（可选）

Redis 默认关闭，单机部署无需配置。启用后用于分布式限流与公开配置缓存；连接失败或超时会在短时间内自动降级为进程内限流与无缓存模式，不会阻塞登录、上传、下载、取件与配置保存。

| 配置项 | 环境变量 | 默认值 | 说明 |
|--------|----------|--------|------|
| `redis_enabled` | `REDIS_ENABLED` | `0` | 是否启用 Redis；只设置 `REDIS_URL` 时自动启用 |
| `redis_url` | `REDIS_URL` | 空 | `redis://` 或 `rediss://` 连接地址，可含用户名、密码与数据库编号；后台不回显明文 |
| `redis_prefix` | `REDIS_PREFIX` | `qingyu:share:` | 限流与缓存键统一前缀 |
| `redis_timeout_seconds` | `REDIS_TIMEOUT_SECONDS` | `2` | 连接与健康检查超时（1-30 秒；业务调用最多等待 1 秒即回落内存） |

环境变量优先级高于数据库与后台设置；被环境变量接管的字段在「系统概览」中会禁用编辑并显示说明，后台保存不会覆盖环境变量。键名复用：`config:auth`、`config:public` 用于 30 秒公开配置缓存（保存配置或修改 OAuth 服务商后立即失效），`ratelimit:{bucket}:{identity}:{windowSeconds}` 用于限流计数。

## 存储设置

### 存储类型

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `file_storage` | string | `local` | 存储后端类型 |
| `storage_path` | string | `""` | 自定义存储路径 |
| `storage_limit` | int | `0` | 总存储配额（字节），0 表示不限制 |

支持的存储类型：
- `local` - 本地存储
- `s3` - S3 兼容存储（AWS S3、阿里云 OSS、MinIO 等）
- `onedrive` - OneDrive 存储
- `webdav` - WebDAV 存储
- `opendal` - OpenDAL 存储

详细的存储配置请参考 [存储配置](/guide/storage)。

## 配置示例

### 示例 1：小型个人使用

适合个人或小团队使用，限制较宽松：

```jsonc
{
    "name": "我的文件分享",
    "upload_size": 52428800,        # 50MB
    "upload_minute": 5,             # 5分钟
    "upload_count": 20,             # 最多20次
    "expire_style": ["day", "hour", "count"],
    "show_admin_addr": 1
}
```

### 示例 2：公开服务

适合公开服务，需要更严格的限制：

```jsonc
{
    "name": "公共清羽分享",
    "upload_size": 10485760,        # 10MB
    "upload_minute": 1,             # 1分钟
    "upload_count": 5,              # 最多5次
    "error_minute": 5,              # 5分钟
    "error_count": 3,               # 最多3次错误
    "expire_style": ["hour", "minute", "count"],
    "max_save_seconds": 86400,     # 最长保存1天
    "show_admin_addr": 0
}
```

### 示例 3：企业内部使用

适合企业内部使用，支持大文件和分片上传：

```jsonc
{
    "name": "企业文件中转站",
    "upload_size": 1073741824,      # 1GB
    "enable_chunk": 1,              # 启用分片上传
    "upload_minute": 10,            # 10分钟
    "upload_count": 100,            # 最多100次
    "expire_style": ["day", "hour", "count"],
    "file_storage": "s3",          # 使用S3存储
    "show_admin_addr": 1
}
```

::: warning 配置示例
以上字典仅用于展示配置值组合，不是可直接编辑的配置文件。管理员密码请在初始化页面或管理面板中设置。
:::

## 下一步

- [存储配置](/guide/storage) - 了解如何配置不同的存储后端
- [安全设置](/guide/security) - 了解如何增强系统安全性
- [文件分享](/guide/share) - 了解文件分享功能
