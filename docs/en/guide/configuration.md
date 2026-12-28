# Configuration Guide

QingyuShare provides rich configuration options. Prefer the admin panel; directly editing the database can introduce invalid types or break security settings.

## Configuration Methods

QingyuShare supports two configuration methods:

1. **Console Settings** (Recommended): Open `/console/` and use **Site configuration / Login verification / Log audit / Operations overview**
2. **Database Configuration**: Configuration is stored in the `data/filecodebox.db` database

::: tip Note
On first startup, the system uses default configuration from `core/settings.py`. Modified configurations are saved to the database.
:::

## Basic Settings

### Site Information

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `name` | string | `清羽分享` (QingyuShare) | Site name, displayed in page title and navigation bar |
| `description` | string | `轻量、安全的文件与文本分享服务` | Site description, used for SEO |
| `keywords` | string | `清羽分享, QingyuShare, 文件分享, 文件中转, 口令分享` | Site keywords, used for SEO |
| `server_host` | string | `0.0.0.0` | Service listening address |
| `server_port` | int | `12345` | Service listening port |
| `server_workers` | int | `1` | Worker count; keep one worker for SQLite deployments |

### Notification Settings

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `notify_title` | string | `系统通知` | Notification title |
| `notify_content` | string | Welcome message | Notification content, supports HTML |
| `page_explain` | string | Legal disclaimer | Disclaimer text shown below the card on the public retrieve and send pages (line breaks supported; hidden when empty) |
| `robots_text` | string | `User-agent: *\nDisallow: /` | robots.txt content |

## Upload Settings

### File Upload Limits

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `open_upload` | int | `1` | Enable upload functionality (1=enabled, 0=disabled) |
| `upload_size` | int | `10485760` | Maximum single file upload size (bytes), default 10MB |
| `enable_chunk` | int | `0` | Enable chunked upload (1=enabled, 0=disabled) |
| `max_chunk_count` | int | `1000` | Maximum chunks per upload session; 0 means no limit |
| `max_chunk_size` | int | `16777216` | Maximum single chunk size (bytes, default 16MB); 0 means no limit |
| `max_concurrent_chunk_uploads` | int | `4` | Global concurrent chunk request limit; 0 means no limit |
| `mcp_max_body_size` | int | `16777216` | MCP request body cap (bytes, default 16MB); 0 means no extra cap beyond the `upload_size`-derived value and 64MB hard ceiling |
| `allowed_file_types` | list | `["*"]` | Allowed extensions; `*` allows every file type |
| `code_generate_type` | string | `"secret"` | Retrieval code style: `secret` generates 5 uppercase letters/digits; `number` generates 5 digits. Also drives retrieval-page validation and whether the keypad shows the letter toggle |

::: warning Note
`upload_size` is in bytes. 10MB = 10 * 1024 * 1024 = 10485760 bytes
:::

### Upload Rate Limiting

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `upload_minute` | int | `1` | Upload limit time window (minutes) |
| `upload_count` | int | `10` | Maximum uploads allowed within the time window |

Example: Default configuration allows up to 10 uploads per minute.

### Guest and Logged-in User Quotas

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `guest_daily_upload_bytes` | int | `0` | Guest daily upload bytes limit; tracked per source IP (IPv6 grouped by /64); 0 means unlimited |
| `guest_daily_upload_count` | int | `0` | Guest daily upload count limit; 0 means unlimited |
| `guest_daily_download_bytes` | int | `0` | Guest daily download bytes limit; 0 means unlimited |
| `guest_daily_download_count` | int | `0` | Guest daily download count limit; 0 means unlimited |
| `default_daily_upload_bytes` | int | `0` | Default daily upload bytes limit for logged-in users; 0 means unlimited |
| `default_daily_upload_count` | int | `0` | Default daily upload count limit for logged-in users; 0 means unlimited |
| `default_daily_download_bytes` | int | `0` | Default daily download bytes limit for logged-in users; 0 means unlimited |
| `default_daily_download_count` | int | `0` | Default daily download count limit for logged-in users; 0 means unlimited |
| `default_download_bytes_limit` | int | `0` | Default lifetime download bytes limit for logged-in users; 0 means unlimited |
| `default_storage_bytes_limit` | int | `0` | Default storage space limit for logged-in users, based on currently held files; 0 means unlimited |

- Configure both groups together under **Site configuration → Quota policy**; per-user overrides are available in **Users**.
- Daily usage resets per natural day (UTC+8); administrators are exempt from daily quotas.

### File Expiration Settings

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `expire_style` | list | `["day","hour","minute","count"]` | Available expiration methods |
| `default_expire_style` | string | `"day"` | Default expiration mode selected when creating a share; must be enabled in `expire_style` |
| `default_expire_value` | int | `1` | Default expiration value filled in when creating a share (1-100, clamped to limits) |
| `max_save_seconds` | int | `604800` | Maximum selectable share lifetime (seconds), 1 hour to 30 days |
| `storage_hard_days` | int | `60` | Hard storage lifetime ceiling in days (1-365); files are cleaned automatically after this many days from creation or renewal, including count-based shares that were never downloaded; cannot be lower than `max_save_seconds` in days |
| `max_expire_count` | int | `100` | Hard cap for count-based downloads (1-100) |
| `default_download_limit` | int | `20` | Default download limit for time-based shares (1-100) |
| `file_renew_days` | int | `7` | Default days filled in when users renew their own share (1-365, cannot exceed `storage_hard_days`) |
| `chunk_expire_hours` | int | `24` | Retention hours for presigned and unfinished chunk uploads (1-168) |

Expiration methods explained:
- `day` - Expire by days
- `hour` - Expire by hours
- `minute` - Expire by minutes
- `count` - Expire by download count; remains available until the `storage_hard_days` ceiling if downloads are not exhausted

File renewal: with `self_renew_enabled` on, users can renew their own still-active shares. Renewal days only need to stay within the storage hard ceiling (`storage_hard_days`); there is no separate renewal window or cooldown. A successful renewal refreshes the hard ceiling from the renewal moment (`now + storage_hard_days`) and caps the new expiry to that refreshed ceiling without resetting the used download count. Admin quick renewal follows the same rule.

`forever` is removed: every new share has a finite expiry and finite pickup count.

## Theme Settings

### Theme Selection

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `themes_select` | string | `themes/2024` | Currently active theme |
| `themes_choices` | list | See below | Available themes list |

Only the bundled 2024 paper-journal theme is included; legacy themes were removed:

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

### Interface Style

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `opacity` | float | `0.9` | Interface opacity (0-1) |
| `background` | string | `""` | Custom background image URL, empty uses default background |

## Admin Settings

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `admin_token` | string | Set during setup | Admin login password |
| `show_admin_addr` | int | `0` | Show admin panel entry on homepage (1=show, 0=hide) |
| `admin_session_expire` | int | `86400` | Admin session lifetime in seconds (1-7 whole days, default 1 day); the cookie uses absolute expiry and is never sliding |

::: danger Security Warning
The setup page is shown automatically while the system is uninitialized. Complete setup before exposing a production service to the public internet.
:::

## Security Settings

### Error Rate Limiting

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `error_minute` | int | `1` | Error limit time window (minutes) |
| `error_count` | int | `10` | Maximum errors allowed within the time window |
| `trusted_proxies` | list | `[]` | Trusted reverse-proxy IPs used to resolve client addresses |

This setting prevents brute-force attacks on extraction codes.

## Site Appearance and Footer

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `custom_css` | string | `""` | Custom CSS (max 256 KB), served as `/site/custom.css?v=<hash>` in the console and public `<head>` after theme styles |
| `custom_js` | string | `""` | Custom JS (max 256 KB), served as `/site/custom.js?v=<hash>` with `defer` after page scripts |
| `icp_number` | string | `""` | ICP filing number (max 120 chars); when set, shown in the public footer linking to the MIIT filing site |
| `gongan_number` | string | `""` | Public security filing number (max 120 chars); digits are extracted for the MPS query link |
| `personal_homepage_url` | string | `""` | Personal homepage URL, full `http(s)` URL only; hidden when empty |
| `personal_blog_url` | string | `""` | Personal blog URL, full `http(s)` URL only; hidden when empty |

- Each footer field is optional; when all four are empty no footer is rendered. The footer is written into public HTML server-side with no extra request.
- Custom CSS / JS use a content hash as the version: matching versions are cached long-term as `immutable`, while HTML stays `no-cache` so it immediately points at the new version; requests without or with a mismatched version return `no-cache` and support `ETag` / `304`.
- Only when custom CSS is configured does the console CSP relax `style-src` / `font-src` to `https:`; `script-src` / `connect-src` always stay same-origin and are not relaxed by custom JS. Only paste trusted code.
- Safe recovery mode: `/console/?safe=1` (or `?safe=true`) skips custom CSS / JS; sign in with the existing admin account and clear **Site appearance**.
- The console and public pages use system font stacks by default; no webfonts are bundled or fetched from external networks. Define custom fonts via `@font-face` in `custom_css` and override `--font-body` / `--font-display` (console) or `--p-font-body` / `--p-font-display` (public pages). `<head>` preloads the stylesheet, while the remote font still follows `font-display`; use `font-display: block` and preload the font if fallback text must not show first.

## Logs and Optional Redis

### Log Retention

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `log_retention_days` | int | `90` | Audit log retention in days (1-3650); expired rows are removed hourly in batches by a background task. Configurable under **Log audit → Retention policy**, which also triggers a cleanup immediately |

### Redis Cache (Optional)

Redis is disabled by default and is not required for single-instance deployments. When enabled it backs distributed rate limiting and public config caching; connection failures or timeouts automatically degrade to in-process rate limiting and uncached reads without blocking login, upload, download, retrieval, or settings saves.

| Setting | Environment variable | Default | Description |
|---------|----------------------|---------|-------------|
| `redis_enabled` | `REDIS_ENABLED` | `0` | Enable Redis; setting only `REDIS_URL` enables it automatically |
| `redis_url` | `REDIS_URL` | empty | `redis://` or `rediss://` URL, optionally with username, password, and database index; never returned in clear text |
| `redis_prefix` | `REDIS_PREFIX` | `qingyu:share:` | Shared prefix for rate-limit and cache keys |
| `redis_timeout_seconds` | `REDIS_TIMEOUT_SECONDS` | `2` | Connect and health-probe timeout (1-30 seconds); request-path calls wait at most 1 second before falling back to in-process memory |

Environment variables override database and console settings. Fields controlled by the environment are disabled in **System overview** with an explanatory notice, and saving from the console never overwrites the environment value. Reused keys: `config:auth` and `config:public` hold public config for 30 seconds (invalidated immediately when settings or OAuth providers change), while `ratelimit:{bucket}:{identity}:{windowSeconds}` stores rate-limit counters.

## Storage Settings

### Storage Type

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `file_storage` | string | `local` | Storage backend type |
| `storage_path` | string | `""` | Custom storage path |
| `storage_limit` | int | `0` | Total storage quota in bytes; 0 means unlimited |

Supported storage types:
- `local` - Local storage
- `s3` - S3-compatible storage (AWS S3, Aliyun OSS, MinIO, etc.)
- `onedrive` - OneDrive storage
- `webdav` - WebDAV storage
- `opendal` - OpenDAL storage

For detailed storage configuration, see [Storage Configuration](/en/guide/storage).

## Configuration Examples

### Example 1: Small Personal Use

Suitable for personal or small team use with relaxed limits:

```jsonc
{
    "name": "My File Share",
    "upload_size": 52428800,        # 50MB
    "upload_minute": 5,             # 5 minutes
    "upload_count": 20,             # Max 20 uploads
    "expire_style": ["day", "hour", "count"],
    "show_admin_addr": 1
}
```

### Example 2: Public Service

Suitable for public services requiring stricter limits:

```jsonc
{
    "name": "Public File Box",
    "upload_size": 10485760,        # 10MB
    "upload_minute": 1,             # 1 minute
    "upload_count": 5,              # Max 5 uploads
    "error_minute": 5,              # 5 minutes
    "error_count": 3,               # Max 3 errors
    "expire_style": ["hour", "minute", "count"],
    "max_save_seconds": 86400,     # Max retention 1 day
    "show_admin_addr": 0
}
```

### Example 3: Enterprise Internal Use

Suitable for enterprise internal use with large file and chunked upload support:

```jsonc
{
    "name": "Enterprise File Transfer",
    "upload_size": 1073741824,      # 1GB
    "enable_chunk": 1,              # Enable chunked upload
    "upload_minute": 10,            # 10 minutes
    "upload_count": 100,            # Max 100 uploads
    "expire_style": ["day", "hour", "count"],
    "file_storage": "s3",          # Use S3 storage
    "show_admin_addr": 1
}
```

::: warning Configuration examples
These dictionaries illustrate combinations of values; they are not editable configuration files. Set the admin password through first-run setup or the admin panel.
:::

## Next Steps

- [Storage Configuration](/en/guide/storage) - Learn how to configure different storage backends
- [Security Settings](/en/guide/security) - Learn how to enhance system security
- [File Sharing](/en/guide/share) - Learn about file sharing features
