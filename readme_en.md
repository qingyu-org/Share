<div align="center">

<img src="./docs/public/logo_small.png" alt="FileCodeBox" width="96" />

# FileCodeBox

### Share files like picking up a package

A lightweight, modern, self-hosted file sharing service. No account required—upload, share the passcode, and retrieve.

[Live Demo](https://share.lanol.cn)　·　[Documentation](https://fcb-docs.aiuo.net/en/)　·　[简体中文](./readme.md)

[![Release](https://img.shields.io/github/v/release/qingyu-org/Share?style=flat-square&color=111111)](https://github.com/qingyu-org/Share/releases/latest)
[![Container](https://img.shields.io/badge/GHCR-qingyu--org%2Fshare-111111?style=flat-square&logo=github)](https://github.com/qingyu-org/Share/pkgs/container/share)
[![Stars](https://img.shields.io/github/stars/qingyu-org/Share?style=flat-square&logo=github&color=111111)](https://github.com/qingyu-org/Share/stargazers)
[![License](https://img.shields.io/github/license/qingyu-org/Share?style=flat-square&color=111111)](./LICENSE)

<br />

<img src="./.github/images/readme/banner_en.webp" alt="FileCodeBox" width="100%" />

</div>

## Start with one command

```bash
docker run -d --restart unless-stopped \
  -p 12345:12345 \
  -v ./data:/app/data \
  -e APP_ENV=production \
  -e LOG_LEVEL=warning \
  --log-opt max-size=10m \
  --log-opt max-file=3 \
  --name filecodebox \
  ghcr.io/qingyu-org/share:2.11.0 # x-release-please-version
```

Open `http://localhost:12345` and complete first-run setup. Pin a version in production; `latest` tracks the newest stable release.

## First run: setup and admin account

FileCodeBox ships with **no default admin account or password**. On first start:

1. Open `http://localhost:12345/setup`
2. Set the admin account name (defaults to `admin`), password (at least 8 characters) and site name
3. You are redirected to `http://localhost:12345/console/`

Sign in with the admin account you set during setup (defaults to `admin`) and that password.

- Admin console: `/console/` (the legacy `/#/admin` entry still works)
- Regular users: create them under **Users**, or enable registration
- Forgot the admin password: stop the service and run `./qingyu-share reset-admin-password` on a host with access to the data directory, then enter the new password interactively. The reset rotates the session secret and keeps accounts, shares and configuration. With Docker: `docker compose stop file-code-box && docker compose run --rm --no-deps file-code-box reset-admin-password`
- Back up the whole `data/` directory before upgrading; the SQLite database migrates automatically at startup

## Local preview (without Docker)

The repository does not ship the built `themes/` bundle, so when running from source:

- `/console/` is fully usable (login, upload, user management, logs, settings)
- The public homepage `/` returns 404 until theme assets exist

Go 1.26 or newer is required:

```bash
go build -o qingyu-share ./cmd/qingyu-share
./qingyu-share serve
```

Then open `http://127.0.0.1:12345/setup`, and afterwards `http://127.0.0.1:12345/console/`.

For the full public site, use Docker (which builds the themes) or copy a build of [FileCodeBoxFronted](https://github.com/vastsa/FileCodeBoxFronted) into `themes/2024/`. On Windows use `go build -o qingyu-share.exe ./cmd/qingyu-share` and run `.\qingyu-share.exe serve`.

## Docker notes

- Multi-stage image: a Node stage builds the 2023/2024 themes, a Go stage compiles a static single binary, and the Debian slim runtime keeps only the binary, static assets, and glibc (required by the OpenDAL native library). The first build needs network access.
- All data lives in `/app/data` (`filecodebox.db`, uploads, `ip2region.xdb`). Upgrading means swapping the image and keeping the volume; legacy Python SQLite databases migrate in place.
- Keep `WORKERS=1`: rate limiters and the config write lock are per-process.
- Behind a reverse proxy, set `FORWARDED_ALLOW_IPS` to the proxy network and fill in **Public site URL** in the console. Otherwise logs and rate limits only see the proxy IP, and OAuth callbacks may be wrong.
- Health check: `GET /health` (responds before setup too). Both the image and `docker-compose.yml` define one; compose also passes the proxy variable.
- Compose: `docker compose up -d` (data in the `fcb-data` volume); change the version by editing `image`.
- Build from this repository: `docker build -t filecodebox:local .`, then set `image` in `docker-compose.yml` to `filecodebox:local` (or use `build: .`). The release workflow publishes `ghcr.io/<your-repo>` images and cross-platform archives.

## MCP for AI clients

FileCodeBox supports **MCP over Streamable HTTP**, allowing compatible AI clients to create text and file shares. Use `http://<your-server>:12345/mcp` (or `http://localhost:12345/mcp` for a local instance). No token is required by default. The available tools are `share_text` and `share_file`. If guest uploads are disabled or MCP token validation is enabled, configure `Authorization: Bearer <admin token>` in the client.

See the [MCP integration guide](https://fcb-docs.aiuo.net/en/guide/mcp).

## Accounts and console

The unified console lives at `/console/`. Admins and regular users share one interface, and admins can switch between **Admin** and **User** from the top-left.

- **Recommended policy**: require login to upload, allow guest downloads. Both switches are editable in the admin console.
- **User center**: daily traffic and counts, held files, expiry and one-click renewal, upload/download records.
- **Admin console**: users and quotas, all files, audit logs, auth settings, OAuth2 providers, ip2region IP database.
- **Authentication**: username/password, email codes, OAuth2/OIDC (bring your own SSO).
- **Audit**: uploads/downloads/logins/renewals record IP, region, file name and size, retained for 30 days by default.

See [Accounts and permissions](https://fcb-docs.aiuo.net/en/guide/account).

## Simple, yet capable

<table>
<tr>
<td width="33%" valign="top"><b>Share instantly</b><br /><sub>Files and text in one flow, with drag, paste, batch, and chunked uploads.</sub></td>
<td width="33%" valign="top"><b>Expire on your terms</b><br /><sub>Expire by time or retrieval count, keep forever, and clean up automatically.</sub></td>
<td width="33%" valign="top"><b>Own your data</b><br /><sub>Local, S3, OneDrive, WebDAV, and OpenDAL storage on infrastructure you control.</sub></td>
</tr>
</table>

## From sharing to administration

<table>
<tr>
<td width="50%"><img src="./.github/images/readme/send.webp" alt="File sharing screen" /></td>
<td width="50%"><img src="./.github/images/readme/dashboard.webp" alt="Admin dashboard" /></td>
</tr>
</table>

<table>
<tr>
<td width="33%"><img src="./.github/images/readme/login.webp" alt="Admin login" /></td>
<td width="33%"><img src="./.github/images/readme/files.webp" alt="File management" /></td>
<td width="33%"><img src="./.github/images/readme/settings.webp" alt="System settings" /></td>
</tr>
</table>

<div align="center">

`Go`　`Vue 3`　`SQLite`　`Docker`　`S3`　`WebDAV`　`Dark Mode`

</div>

## Learn more

- [Getting started](https://fcb-docs.aiuo.net/en/guide/getting-started) · deployment, setup, and upgrades
- [Storage](https://fcb-docs.aiuo.net/en/guide/storage) · local and object storage
- [Security](https://fcb-docs.aiuo.net/en/guide/security) · rate limits, sessions, and access protection
- [API reference](https://fcb-docs.aiuo.net/en/api/) · upload, retrieval, and administration
- [Frontend source](https://github.com/vastsa/FileCodeBoxFronted) · the active 2024 theme

## Contributing

[Issues](https://github.com/vastsa/FileCodeBox/issues/new/choose) and pull requests are welcome. FileCodeBox is released under [LGPL-3.0](./LICENSE).

## Disclaimer

Use FileCodeBox only for lawful file and text sharing. Do not upload, store, or distribute illegal, infringing, or unauthorized content. Operators are responsible for deployment security, data compliance, and content moderation.

<div align="center">

**If FileCodeBox helps you, consider leaving a Star.**

</div>
