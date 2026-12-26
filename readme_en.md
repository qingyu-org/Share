<div align="center">

<img src="./docs/public/logo_small.png" alt="QingyuShare" width="112" />

# QingyuShare

### A lightweight, secure, self-hosted file & text relay

Share files like picking up a package: upload, hand over the code, retrieve.

[![Release](https://img.shields.io/github/v/release/qingyu-org/Share?style=flat-square&color=111111)](https://github.com/qingyu-org/Share/releases/latest)
[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Container](https://img.shields.io/badge/GHCR-qingyu--org%2Fshare-111111?style=flat-square&logo=github)](https://github.com/qingyu-org/Share/pkgs/container/share)
[![License](https://img.shields.io/github/license/qingyu-org/Share?style=flat-square&color=111111)](./LICENSE)

[Live instance](https://share.liushen.fun)　·　[Documentation](https://fcb-docs.aiuo.net/en/)　·　[简体中文](./readme.md)

<br />

<img src="./.github/images/readme/banner_en.webp" alt="QingyuShare" width="100%" />

</div>

## ✨ Why QingyuShare

<table>
<tr>
<td width="33%" valign="top"><b>Multi-user & one console</b><br /><sub>Admins and regular users share one responsive console. The site login accepts username/email + password, alongside OAuth, email codes, and per-user quotas.</sub></td>
<td width="33%" valign="top"><b>Content deduplication</b><br /><sub>Identical files are hashed with SHA-256 and share one stored object through <code>ref_cnt</code>. Deleting or expiring a share only releases its reference; the object is removed when the last reference goes away.</sub></td>
<td width="33%" valign="top"><b>Flexible uploads</b><br /><sub>Files, text, drag-and-drop, paste, batch, resumable chunked uploads, and presigned direct or proxy uploads—all through the right path for the job.</sub></td>
</tr>
<tr>
<td width="33%" valign="top"><b>Expire on your terms</b><br /><sub>Expire by day, hour, minute, or retrieval count (permanent shares are blocked), within hard limits. Expired shares are cleaned automatically with retryable background tasks.</sub></td>
<td width="33%" valign="top"><b>Own your data</b><br /><sub>Local disk, S3, WebDAV, OneDrive, and OpenDAL backends, plus optional Redis for rate limiting and public config caching with automatic in-memory fallback.</sub></td>
<td width="33%" valign="top"><b>Security first</b><br /><sub>scrypt password hashes, JWT session rotation, same-origin CSRF checks, per-user authorization boundaries, rate limits, and detailed audit logs.</sub></td>
</tr>
</table>

## 🚀 Start with one command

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

Open `http://localhost:12345` to run the first-time setup. Pin a version in production; `latest` tracks the newest stable release.

Or use the Compose file included in this repository:

```bash
docker compose up -d
```

## 🧭 First run: setup and admin account

QingyuShare ships with **no default account or password**. On first start:

1. Open `http://localhost:12345/setup`
2. Set the site name, admin account name (defaults to `admin`), and an admin password (at least 8 characters)
3. After setup you are redirected to the login page and can sign in with that admin account

- **Unified console**: `/console/`, shared by admins and regular users; admins switch between **Admin** and **User** views from the top-left switch, with each side remembering its last page
- **Public site login**: the login page at `/` also accepts username/email + password, so regular users can sign in for upload and other account features
- **Regular users**: create them under **Users** in the admin console, or enable registration
- **Forgot the admin password**: stop the service and run `./qingyu-share reset-admin-password` on a host with access to the data directory, then enter the new password interactively. The reset rotates the session secret and keeps accounts, shares, and configuration. With Docker:

```bash
docker compose stop qingyu-share
docker compose run --rm --no-deps qingyu-share reset-admin-password
```

> Back up the entire `data/` directory before upgrading or migrating. The SQLite database migrates automatically at startup.

## 🐳 Docker and deployment

- **Multi-stage build**: a Node stage pulls and builds the single 2024 theme (including the multi-user login, CAPTCHA, and paper-journal patches plus the Qingyu brand icon); a Go stage compiles a single binary; the Debian slim runtime keeps only the binary, static assets, and the glibc required by OpenDAL's native library.
- **Data directory**: `/app/data` stores `filecodebox.db`, uploaded files, and more (the ip2region IPv4/IPv6 databases are embedded in the binary). Upgrading only requires swapping the image and keeping the volume.
- **Single process**: keep `WORKERS=1`; in-process rate limiters and the config write lock are not shared across processes.
- **Reverse proxy**: set `FORWARDED_ALLOW_IPS` to the proxy network and fill in **Public site URL** under **Site configuration → Site appearance** in the console so logs show the right client IP and OAuth callbacks are correct.
- **Health check**: both the image and Compose define a `GET /health` health check that also responds 200 before setup.
- **Build locally**: `docker build -t qingyu-share:local .`, then set `image` in `docker-compose.yml` to `qingyu-share:local` or use `build: .`.

Common environment variables:

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `12345` | Listen port |
| `HOST` | `0.0.0.0` | Listen address |
| `APP_ENV` | `production` | Runtime environment |
| `WORKERS` | `1` | Keep single worker |
| `LOG_LEVEL` | `warning` | Log level |
| `ACCESS_LOG` | `false` | Enable per-request access logs |
| `FORWARDED_ALLOW_IPS` | empty | Trusted reverse proxy networks |
| `APP_BASE_DIR` | auto-detect | Root for static assets and data |
| `DB_PATH` | `<data dir>/filecodebox.db` | SQLite database path |
| `OPENDAL_CACHE_DIR` | `/tmp/opendal-go` | OpenDAL native library cache |
| `REDIS_URL` | empty | Optional Redis URL (`redis://` or `rediss://`); enables Redis by default when set, also configurable under **System overview** |
| `REDIS_ENABLED` | follows `REDIS_URL` | Explicitly enable / disable Redis (`1/0`) |
| `REDIS_PREFIX` | `qingyu:share:` | Shared prefix for rate-limit and cache keys |
| `REDIS_TIMEOUT_SECONDS` | `2` | Redis connect and health-probe timeout (1-30s); request-path calls wait at most 1s before falling back to in-process memory |

## 💻 Local preview and development

Running from source requires Go 1.26 or newer:

```bash
go build -o qingyu-share ./cmd/qingyu-share
./qingyu-share serve
```

- Windows: `go build -o qingyu-share.exe ./cmd/qingyu-share`, then run `.\qingyu-share.exe serve`
- Setup page: `http://127.0.0.1:12345/setup`
- Console: `http://127.0.0.1:12345/console/`
- The repository does not ship built `themes/` assets, so the public homepage `/` needs a theme build when running from source; `/console/` works directly
- For the complete public site, use Docker (which builds the themes) or copy a build of [QingyuShareFronted](https://github.com/qingyu-org/Share) into `themes/2024/`

## 🧩 Core features

### Sharing and retrieval

- Files and text in one flow, with drag-and-drop, paste, batch, chunked upload, and resume
- Always-available proxy downloads and presigned direct uploads; `HEAD` probes do not consume retrieval counts or quotas
- Expire by time or finite retrieval count (no `forever` or huge count), with automatic cleanup
- Duplicate files reuse an existing stored object while each share keeps its own code, name, and expiry policy

### Accounts and administration

- Username / email + password login, email verification codes, OAuth2 login and account binding; email auth switches default off and stay locked until SMTP is tested
- Personal space (for both users and admins): uploads, downloads, held files, and activity records scoped to the signed-in account; user accounts are permanent, with daily / lifetime usage, per-user quotas, and password-verified file renewal within the storage hard lifetime ceiling (the ceiling refreshes after renewal)
- Admin console: four menu groups (Operations overview: dashboard, system configuration, users, files; Log audit: system log, access log, retention policy; Site configuration: site appearance, storage policy, geo resolution; Login verification: verification policy, SMTP, OAuth providers, CAPTCHA, access control, IP blacklist). Access log offers quick downloads for active files; site appearance combines site info, public page appearance, announcements/SEO, footer links and custom CSS / JS
- Admin-configurable defaults: expiry mode / value, single-share time limit, storage hard lifetime ceiling (60 days by default), file-renewal days, unfinished upload retention, rate limits, cookie lifetimes, and automatic IP ban thresholds
- Admins can toggle guest uploads, login-required downloads, and registration; works smoothly from a single admin to a multi-user deployment
- Every admin endpoint requires an admin identity, and user endpoints are isolated by the authenticated identity to prevent horizontal and vertical privilege escalation

### Storage and AI

- **Storage backends**: local directory, S3, WebDAV, OneDrive, and OpenDAL (S3 / GCS / Azure Blob, etc.)
- **Optional Redis**: enable through deployment environment variables or **System overview** for distributed rate limits and public config caching; disabled or unreachable Redis falls back to in-process memory without blocking login, upload, download, or retrieval
- **MCP**: Streamable HTTP with `share_text` and `share_file` tools; no token required by default, or require an admin token
- **Auditing**: uploads, downloads, logins, and file renewals record IP, region, file name, and size, retained for 90 days by default (configurable in **Log audit → Retention policy**, with automatic batched cleanup); the read-only **Access log** lists storage uploads and retrievals with quick downloads for active files

## 📦 Migrating from legacy QingyuShare

- Point the new image at the existing `data/` directory: the SQLite database is upgraded in place, historical columns are added, legacy settings keys are normalized, and accounts, shares, logs, and configuration are preserved
- Legacy stored files and theme resources remain compatible; existing codes, downloads, and expiry policies keep working
- New `ref_cnt` and file hash columns are added automatically; legacy files start with a single reference
- Stop the old container and back up the whole `data/` directory before migrating

## 🖼️ Screenshots

<table>
<tr>
<td width="50%"><img src="./.github/images/readme/send.webp" alt="File sharing screen" /></td>
<td width="50%"><img src="./.github/images/readme/dashboard.webp" alt="Admin console" /></td>
</tr>
</table>

<table>
<tr>
<td width="33%"><img src="./.github/images/readme/login.webp" alt="Login screen" /></td>
<td width="33%"><img src="./.github/images/readme/files.webp" alt="File management" /></td>
<td width="33%"><img src="./.github/images/readme/settings.webp" alt="System settings" /></td>
</tr>
</table>

<div align="center">

`Go`　`Vue 3`　`SQLite`　`Docker`　`OpenDAL`　`S3`　`WebDAV`　`OneDrive`　`Dark Mode`

</div>

## 📚 Learn more

- [Getting started](https://fcb-docs.aiuo.net/en/guide/getting-started) · deployment, setup, and upgrades
- [Accounts and permissions](https://fcb-docs.aiuo.net/en/guide/account) · admins and regular users
- [Storage](https://fcb-docs.aiuo.net/en/guide/storage) · local and object storage
- [Security](https://fcb-docs.aiuo.net/en/guide/security) · rate limits, sessions, and access protection
- [MCP integration](https://fcb-docs.aiuo.net/en/guide/mcp) · AI client setup
- [API reference](https://fcb-docs.aiuo.net/en/api/) · upload, retrieval, and administration
- [Frontend source](https://github.com/qingyu-org/Share) · 2024 theme

## 🤝 Contributing

[Issues](https://github.com/qingyu-org/Share/issues/new/choose) and pull requests are welcome. QingyuShare is released under [LGPL-3.0](./LICENSE).

## ⚠️ Disclaimer

Use QingyuShare only for lawful file and text sharing. Do not upload, store, or distribute illegal, infringing, or unauthorized content; operators are responsible for deployment security, data compliance, and content moderation.

<div align="center">

**If QingyuShare helps you, consider leaving a Star.**

</div>
