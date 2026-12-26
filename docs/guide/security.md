# 安全设置

清羽分享 提供了多层安全机制来保护您的文件分享服务。本文档介绍如何正确配置安全选项，确保系统安全运行。

## 管理员密码

### 首次初始化

::: danger 重要安全警告
清羽分享 首次启动时不会生成默认管理员密码。请在浏览器中打开站点，按初始化页面设置管理员密码，并妥善保存。
:::

请通过控制台修改管理员密码：

1. 访问 `/console/` 进入控制台
2. 使用当前密码登录（账号 `admin`）
3. 切换到「用户」界面，在顶部导航进入「个人中心 → 个人信息」
4. 在「密码安全」中填写当前密码与新密码（修改管理员账号名在「管理员账号名」卡片，管理员身份始终绑定内置管理员账户）

密码使用 scrypt 哈希存储。修改后会轮换 JWT 密钥，所有管理端与其他会话立即失效。不要向数据库写入明文密码。

### 密码安全建议

- 使用至少 16 个字符的强密码
- 包含大小写字母、数字和特殊字符
- 避免使用常见词汇或个人信息
- 定期更换密码

### 隐藏管理入口

默认情况下，管理面板入口是隐藏的。您可以通过 `show_admin_addr` 配置控制是否在首页显示管理入口：

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `show_admin_addr` | int | `0` | 是否显示管理入口（1=显示，0=隐藏） |

::: tip 建议
在公开服务中，建议保持 `show_admin_addr` 为 `0`，通过直接访问 `/console/` 进入控制台。
:::

## IP 速率限制

清羽分享 内置了基于 IP 的速率限制机制，可以有效防止滥用和攻击。

### 上传频率限制

限制单个 IP 在指定时间内的上传次数：

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `upload_minute` | int | `1` | 上传限制的时间窗口（分钟） |
| `upload_count` | int | `10` | 在时间窗口内允许的最大上传次数 |

**工作原理：**
- 系统记录每个 IP 的上传请求
- 当某 IP 在 `upload_minute` 分钟内的上传次数达到 `upload_count` 时
- 该 IP 的后续上传请求将被拒绝，返回 HTTP 423 错误
- 等待时间窗口过期后，计数器重置

**配置示例：**

```jsonc
# 宽松配置：5分钟内最多上传20次
{
    "upload_minute": 5,
    "upload_count": 20
}

# 严格配置：1分钟内最多上传3次
{
    "upload_minute": 1,
    "upload_count": 3
}
```

### 错误次数限制

限制单个 IP 的错误尝试次数，防止暴力破解提取码：

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `error_minute` | int | `1` | 错误限制的时间窗口（分钟） |
| `error_count` | int | `10` | 在时间窗口内允许的最大错误次数 |

**工作原理：**
- 当用户输入错误的提取码时，系统记录该 IP 的错误次数
- 当错误次数达到 `error_count` 时，该 IP 将被暂时锁定
- 锁定时间为 `error_minute` 分钟
- 锁定期间，该 IP 的所有提取请求都将被拒绝

**配置示例：**

```jsonc
# 防暴力破解配置：5分钟内最多允许3次错误
{
    "error_minute": 5,
    "error_count": 3
}
```

::: warning 注意
默认配置允许每个 IP 在 1 分钟内最多出现 10 次错误。公开服务可根据访问规模适当收紧，并避免误伤共享出口用户。
:::

### 登录与账户保护

- **密码登录**：同一 IP 15 分钟内最多 5 次失败（`login_count` / `login_minute` 可调），成功登录不消耗额度。
- **账号锁定**：同一账号连续 5 次密码错误后锁定 15 分钟。成功登录、邮箱验证码登录、管理员重置密码会自动解锁；管理员也可以在用户列表点击「解锁」。
- **验证码与注册**：注册、发送验证码、重置密码、OAuth 入口有独立的每 IP 限流（5 次/小时、10 次/小时、5 次/小时、20 次/10 分钟），防止刷号和邮件轰炸。
- **IPv6**：限流按 /64 前缀归并，同一网段内轮换地址不能绕过。
- **会话**：控制台登录态在 HttpOnly + SameSite=Lax 的 `fcb_session` Cookie 中，脚本读不到；携带 Cookie 的写请求会校验 `Origin` / `Sec-Fetch-Site`。

更多细节见 [账户与权限](/guide/account)。

## 上传限制

### 文件大小限制

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `upload_size` | int | `10485760` | 单文件最大上传大小（字节），默认 10MB |
| `open_upload` | int | `1` | 是否开启上传功能（1=开启，0=关闭） |

**常用大小换算：**
- 10MB = 10 * 1024 * 1024 = `10485760`
- 50MB = 50 * 1024 * 1024 = `52428800`
- 100MB = 100 * 1024 * 1024 = `104857600`
- 1GB = 1024 * 1024 * 1024 = `1073741824`

### 文件过期设置

通过文件过期机制，可以自动清理过期文件，减少存储占用和安全风险：

| 配置项 | 类型 | 默认值 | 说明 |
|--------|------|--------|------|
| `expire_style` | list | `["day","hour","minute","count"]` | 可选的过期方式 |
| `max_save_seconds` | int | `604800` | 单次分享最大有效期（秒），1 小时到 30 天 |
| `storage_hard_days` | int | `60` | 存储文件时间硬上限（天），超期必然自动清理；按次分享未下载也会清理 |

**过期方式说明：**
- `day` - 按天数过期
- `hour` - 按小时过期
- `minute` - 按分钟过期
- `count` - 按下载次数过期

**安全建议：**

对于公开服务，建议：
1. 保持 `forever` 不可用（系统已强制禁用永久分享）
2. 适当降低 `max_save_seconds` 限制最长保存时间
3. 优先使用 `count` 方式，下载后自动删除

```jsonc
# 公开服务推荐配置
{
    "expire_style": ["hour", "minute", "count"],
    "max_save_seconds": 86400  # 最长保存1天
}
```

### 关闭上传功能

在某些情况下，您可能需要临时关闭上传功能：

```jsonc
{
    "open_upload": 0  # 关闭上传功能
}
```

## 反向代理安全配置

在生产环境中，通常会使用 Nginx 或其他反向代理服务器。以下是安全配置建议：

### Nginx 配置示例

```nginx
server {
    listen 80;
    server_name your-domain.com;
    
    # 强制 HTTPS 重定向
    return 301 https://$server_name$request_uri;
}

server {
    listen 443 ssl http2;
    server_name your-domain.com;
    
    # SSL 证书配置
    ssl_certificate /path/to/cert.pem;
    ssl_certificate_key /path/to/key.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_ciphers ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256;
    ssl_prefer_server_ciphers on;
    
    # 安全头部
    add_header X-Frame-Options "SAMEORIGIN" always;
    add_header X-Content-Type-Options "nosniff" always;
    add_header X-XSS-Protection "1; mode=block" always;
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;
    
    # 限制请求体大小（与 upload_size 配置一致）
    client_max_body_size 100M;
    
    # 传递真实 IP
    location / {
        proxy_pass http://127.0.0.1:12345;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
    
    # 静态资源缓存
    location /assets {
        proxy_pass http://127.0.0.1:12345;
        proxy_cache_valid 200 7d;
        add_header Cache-Control "public, max-age=604800";
    }
}
```

### 关键安全配置说明

**1. 传递真实 IP**

清羽分享 只有在“直接连接方是可信代理”时才会读取转发头，否则一律使用直连地址，防止客户端伪造 `X-Forwarded-For` 绕过限流。信任方式有两种：

- Docker 部署：设置 `FORWARDED_ALLOW_IPS` 为代理网段（Go 服务与健康检查都使用该配置）；
- 源码部署：在后台「登录验证 / 站点配置」把代理地址加入 `trusted_proxies`（如 `127.0.0.1/32,172.16.0.0/12`）。

反向代理需要设置：

```nginx
proxy_set_header Host $host;
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
proxy_set_header X-Forwarded-Proto $scheme;
```

`X-Forwarded-Proto` 用于判断是否 HTTPS：HTTPS 下会话 Cookie 才会带 `Secure`。

**1.1 站点公开地址**

部署在域名或反向代理后，请在「站点配置 → 站点外观 → 站点公开地址」填写外部根地址（如 `https://files.example.com`）。OAuth 回调地址将只由该配置生成，不再信任请求的 Host 头。

**2. 请求体大小限制**

Nginx 的 `client_max_body_size` 应该与 清羽分享 的 `upload_size` 配置一致或略大：

```nginx
client_max_body_size 100M;  # 允许上传最大 100MB
```

**3. HTTPS 加密**

强烈建议在生产环境中启用 HTTPS：
- 保护用户上传的文件内容
- 保护管理员登录凭据
- 防止中间人攻击

### Caddy 配置示例

```nginx
your-domain.com {
    reverse_proxy localhost:12345
    
    header {
        X-Frame-Options "SAMEORIGIN"
        X-Content-Type-Options "nosniff"
        X-XSS-Protection "1; mode=block"
        Strict-Transport-Security "max-age=31536000; includeSubDomains"
    }
}
```

## 安全检查清单

部署 清羽分享 前，请确认以下安全配置：

- [ ] 已完成首次初始化并设置管理员密码（无默认密码）
- [ ] 已隐藏管理入口 `show_admin_addr: 0`
- [ ] 已配置合适的上传频率限制
- [ ] 已配置错误次数限制防止暴力破解
- [ ] 已设置合理的文件大小限制
- [ ] 已配置文件过期策略
- [ ] 已启用 HTTPS 加密
- [ ] 反向代理已传递 Host、X-Forwarded-Proto 与真实 IP
- [ ] 已设置 `FORWARDED_ALLOW_IPS` 或 `trusted_proxies`
- [ ] 已填写「站点公开地址」（使用 OAuth 时必填）
- [ ] 建议保持游客上传关闭，或设置全局 `storage_limit`

## 推荐安全配置

### 公开服务配置

```jsonc
{
    "show_admin_addr": 0,
    "upload_size": 10485760,           # 10MB
    "upload_minute": 1,
    "upload_count": 5,
    "error_minute": 5,
    "error_count": 3,
    "expire_style": ["hour", "minute", "count"],
    "max_save_seconds": 86400,        # 最长1天
    "open_upload": 0,                  # 关闭游客上传
    "download_require_login": 0        # 游客凭口令可下载
}
```

管理员密码不写入配置文件，请在控制台「用户」界面「个人中心 → 个人信息 → 密码安全」中修改。

### 内部服务配置

```jsonc
{
    "show_admin_addr": 1,
    "upload_size": 104857600,          # 100MB
    "upload_minute": 5,
    "upload_count": 50,
    "error_minute": 1,
    "error_count": 5,
    "expire_style": ["day", "hour", "forever"],
    "max_save_seconds": 0,            # 不限制
    "open_upload": 1
}
```

## 下一步

- [配置说明](/guide/configuration) - 了解所有配置选项
- [存储配置](/guide/storage) - 配置安全的存储后端
- [文件分享](/guide/share) - 了解文件分享功能
