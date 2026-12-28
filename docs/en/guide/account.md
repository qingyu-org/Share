# Accounts and permissions

The unified console is available at `/console/`. Admins and regular users share one interface; admins can move between **Personal Space** and **Admin Console** from the top-left workspace switch, with each side remembering its last page.

First-run setup only asks for the admin account name, password and site name; upload and retrieval policies start with safe defaults and can be changed later in the console.

## Admin account

- Set the admin account name (default `admin`) and password on the setup page. The admin is not stored in the regular user table.
- Rename it in the **User** workspace under **Personal** → **Profile** → **Admin account name** (the admin identity always stays bound to the built-in admin account). Renaming requires the current password and rotates the JWT secret, invalidating every session. The admin sidebar no longer includes a profile page; switch to the User workspace to edit admin details.
- Regular users cannot register a name equal to the admin account.
- Forgot the admin password: stop the service and run `./qingyu-share reset-admin-password`, then enter the new password twice interactively. The command only updates the admin password hash and rotates `jwt_secret`; users, shares and other configuration remain intact, while existing sessions are invalidated. With Docker, stop the service first and run `docker compose stop file-code-box && docker compose run --rm --no-deps file-code-box reset-admin-password`.

## Recommended policy

The recommended combination is **login required to upload, guest downloads allowed**:

- `open_upload=0`: only authenticated users (regular users or admins) can upload.
- `download_require_login=0`: anyone with a pickup code can download.
- Set `open_upload=1` to restore guest uploads.

Both switches live under **Admin → Login verification → Login policy → Access**.

## User center

The console lands on **User workspace → Overview** by default; administrators switch to the admin console through **Admin** at the top of the sidebar. Opening the admin console checks the latest GitHub Release of `qingyu-org/Share` and shows a dismissible, subtle notice when a newer version exists; a manual check is also available under **Operations overview → System configuration → Version update**. Update detection only notifies and never auto-upgrades; results are cached for 6 hours and failures degrade silently without affecting the admin console.

Users can view daily and lifetime upload/download traffic and counts, held files, recent records, and manage their own shares (copy code/link, renew within the holding ceiling, delete). User accounts are permanent and never expire or require renewal. File renewal requires current-password verification; renewal days only need to stay within the storage hard lifetime ceiling (`storage_hard_days`). A successful renewal refreshes the hard ceiling from the renewal moment (`now + storage_hard_days`) and caps the new expiry to it without resetting the used download count. There is no separate renewal window or cooldown. Files are visible only to their owner and the admin; admins also get a personal space under uid 0.

## Admin console

The admin console includes:

- **Operations overview**: dashboard (users, files, today's uploads/downloads, 7-day trend, top regions, storage overview and access-protection status), system configuration (version, runtime, SQLite, storage, geo, CAPTCHA, Redis status/config, log cleanup state and background tasks), user management, and file management.
- **Log audit**: system log (all audit events with filters), access log (read-only upload-storage and download-retrieval records with IP and file state; an active file offers a quick download button while expired or deleted files show a grey disabled button), and retention policy (log retention days and automatic cleanup).
- **Site configuration**: site appearance (site info, public page appearance, announcements with SEO/robots.txt, footer links, custom CSS/JS on one page), storage policy (upload/retrieval limits, storage hard lifetime ceiling, self-service renewal, storage backends and MCP access), quota policy (separate daily upload/download quotas for guests and logged-in users), and geo resolution (embedded ip2region IPv4/IPv6 status and region logging toggle).
- **Login verification**: verification policy (access, registration, login methods, sessions and rate limits), email service (SMTP and test email), OAuth2 / OIDC providers, human verification (Cap / GeeTest v4), access control (auto-ban policy), and IP blacklist (manual IP/CIDR rules and auto-banned entries).

The admin sidebar does not include a profile page; switch to the **User** workspace and open **Personal → Profile** to edit the admin avatar, account details, password, third-party bindings, or admin account name.

## Site appearance and footer

Under **Admin → Site configuration → Site appearance** you can configure:

- **Custom CSS / Custom JS**: up to 256 KB each; applied to both the console and public pages.
  - Custom CSS is served from a versioned URL `/site/custom.css?v=<hash>` and linked in `<head>` after theme styles. It is a render-blocking stylesheet, so it applies before first paint and avoids showing default styles first and switching later. Custom JS is loaded with `defer` after page scripts.
  - The version hash changes whenever content changes. Requests matching the current hash return `Cache-Control: public, max-age=31536000, immutable`, so later loads hit the browser cache; HTML stays `no-cache` and a reload picks up the new version URL. `ETag` / `304` are supported.
  - Only when custom CSS is configured does the console CSP relax `style-src` / `font-src` to `https:` for external stylesheets and fonts; `script-src` and `connect-src` always remain same-origin (custom JS loads as a same-origin file without allowing external scripts or requests). Without custom CSS the strict policy remains. Only paste trusted code.
- **Footer links**: ICP filing number, public security filing number, personal homepage, and personal blog. Each field can be left empty; **unset entries are not rendered, and when all four are empty no footer is rendered at all**.
  - The ICP filing number links to the MIIT filing site (`https://beian.miit.gov.cn/`); the public security filing number extracts its numeric code and links to the MPS query page (`https://beian.mps.gov.cn/#/query/webSearch?code=<digits>`).
  - Personal homepage and blog accept full `http(s)` URLs only and render as **个人主页** / **个人博客** links.
  - The footer is rendered server-side into public HTML (home, send/upload, retrieve, etc.) with no extra client request.
- **Safe recovery mode**: if custom CSS / JS makes the console invisible or broken, open `/console/?safe=1` (or `?safe=true`) to skip custom CSS / JS; sign in with the existing admin account, clear the settings under **Site appearance**, then return to `/console/`.
- **Fonts**: the console and public pages use only system font stacks by default; no webfonts are bundled or loaded from external networks. Define fonts with `@font-face` in custom CSS and override the font variables (console `--font-body` / `--font-display`, public pages `--p-font-body` / `--p-font-display`). Note that `<head>` preloads the custom stylesheet, while the remote font file still loads according to `@font-face` `font-display`; use `font-display: block` and preload the font file if you do not want fallback text to appear first.

## Registration requirements

Registration can only be enabled when at least one valid method exists:

1. SMTP is enabled, a test email succeeds, and email-code registration is on, or
2. OAuth registration is enabled with at least one enabled provider.

Otherwise saving auth settings returns 400. When SMTP is missing or unverified, the email registration endpoint is rejected and only OAuth registration is offered.

The email registration, email + password login, and email verification-code login switches default to off. Until SMTP is configured and tested successfully they are locked off and cannot be enabled; changing SMTP settings or losing test verification automatically turns them off and persists the change. A site must keep at least one ordinary login method (password, verified SMTP-backed email code, or OAuth with an enabled provider); the environment administrator can always sign in with the admin password as a recovery path.

The **OAuth login**, **OAuth auto-registration**, and **auto-link by email** switches are likewise locked off and cannot be enabled while no OAuth provider is enabled, and the actual login / registration entry points stay inactive. Saving other auth settings turns these switches off and persists the change; disabling the last provider after auth settings were saved also treats them as off.

## OAuth2 callback

Register this callback URL in your SSO application:

```
https://your-domain/auth/oauth/callback
```

Set **Public site URL** (`public_url`) under **Site configuration → Site appearance** so the callback is derived from configuration rather than the request Host header. Without it the request host is used, matching older deployments.

The callback exchanges a one-time ticket for a session, so the long-lived token never appears in the address bar.

- Login and registration are separate entry points: **Login** requires OAuth login, and **Register** requires the master registration switch plus OAuth registration. To keep existing deployments able to sign in after an upgrade, the master switch becomes authoritative for every new OAuth account once an administrator first saves auth settings: from then on, even with OAuth login and OAuth registration both on, the login entry never creates an account while the master switch is off and reports that registration is closed. An upgrade that already had OAuth enabled gets this policy automatically at startup, and enabling OAuth itself requires saving auth settings, so any site where OAuth works has activated the master switch. The callback re-checks these switches, so turning them off after the redirect still blocks the request.
- Only an address the provider explicitly marks `email_verified: true` may auto-link an existing local account. Unverified or missing markers never merge accounts.
- A new OAuth account must set a local password first. Until then its session can only read its own profile and set the password; uploads, downloads and other APIs return `PASSWORD_SETUP_REQUIRED`. Setting the password issues a full session.
- Binding a provider requires a logged-in user, and the callback verifies that the browser session still belongs to the account that started the bind, so a state value cannot be moved to another session.
- The built-in administrator can also self-service bind and unbind OAuth accounts under the **User** workspace → **Personal** → **Profile** → **Third-party bindings**; after binding, that OAuth account can sign directly into the admin console, and unbinding never affects admin password login.
- Login / registration pages show buttons only when the effective backend switches are on and at least one provider is enabled.

## Quotas and account status

User-level quota values mean:

- `NULL`: follow the global default.
- `0`: unlimited.
- `>0`: explicit limit.

Daily usage is counted per natural day (UTC+8). User accounts are permanent and never expire; file shares still require a finite expiry and retrieval count and fail once expired or exhausted.

Quotas come in three layers:

| Quota | Scope | Notes |
|-------|-------|-------|
| Daily upload/download bytes and counts | Resets daily | Guards against daily abuse |
| Lifetime download bytes `download_bytes_limit` | Cumulative | Once reached, the account cannot download anything |
| Storage `storage_bytes_limit` | Currently held files | Checked against the total size already held before upload |

Admins configure separate guest and logged-in user quotas under **Site configuration → Quota policy**:

- **Guest quota**: daily upload/download bytes and counts, tracked per source IP (IPv6 grouped by /64). It only applies when **Verification policy** allows guest upload / retrieval; exceeding it returns a clear "今日游客…额度已用完" message and does not affect signed-in users.
- **Logged-in user default quota**: daily upload/download bytes and counts, lifetime download bytes, and storage space. Per-user overrides can be set in the user edit dialog; empty follows the global default and `0` means unlimited.
- Administrators are exempt from these daily quotas; single-file size and total site storage limits remain under **Storage policy**.

Count-based expiry (`count`) is also capped by the global `max_expire_count` (default 1000); larger values are rejected with 400 so a share cannot silently become permanent. Time-based shares remain limited by `max_save_seconds` (7 days by default when unset).

## Security

### Session credentials

Console sessions live in the `fcb_session` cookie (`HttpOnly; SameSite=Lax`, plus `Secure` on HTTPS). Scripts cannot read it, so XSS cannot exfiltrate the credential; any legacy token left in `localStorage` is removed when the console loads.

API clients can still use `Authorization: Bearer <token>`. Cookie-authenticated write requests are checked against `Origin` / `Sec-Fetch-Site`; cross-site writes are rejected with 403.

### Login protection

- At most 5 failed password logins per IP per 15 minutes.
- An account is locked for 15 minutes after 5 consecutive failures. Successful login, email-code login, or an admin password reset unlocks it; admins can also click **Unlock** in the user list.
- Registration, email codes, password reset and OAuth entry points have separate per-IP limits (5/hour, 10/hour, 5/hour, 20/10 minutes).
- Unknown accounts still run an equivalent password hash check, so response time does not reveal whether an account exists.
- Rate limiting keys IPv6 addresses by their /64 prefix, so rotating addresses within one network does not bypass it.

### Browser hardening

Console responses carry a strict CSP (same-origin scripts only), `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff` and `Referrer-Policy`. All responses include `Permissions-Policy`.

### Reverse proxy

- Behind a proxy, set **Public site URL** (`public_url`); OAuth callbacks then ignore the request Host header.
- Add the proxy address to `trusted_proxies` if logs and rate limits should see real client IPs. Otherwise every request looks like the proxy IP and rate limiting applies globally.

## Audit and IP region

Uploads, downloads, logins, registrations, file renewals and admin actions are written to `access_logs`, retained for 90 days by default (`log_retention_days`, configurable under **Log audit → Retention policy**, with automatic batched cleanup). Each record includes user, file, size, IP, User-Agent and region. **Log audit → Access log** lists only storage uploads and retrieval downloads and offers a quick download for active files; expired or deleted files show a grey disabled button.

IP regions use the embedded ip2region xdb databases (IPv4 + IPv6):

- Every image or release build downloads the latest `ip2region_v4.xdb` and `ip2region_v6.xdb` and embeds them, so no runtime download is required.
- Private and reserved addresses are displayed as **Local network** / **Reserved address** instead of raw Reserved fields.
- IPv4/IPv6 readiness is shown under **Site configuration → Geo resolution**; `ip2region_xdb_path` can still override the IPv4 file.
- Turning off **Record IP region** keeps only the IP in logs.

## Human verification

When a rate-limit window exceeds its configured count, a verification card appears if a provider is enabled and fully configured:

- Self-hosted [Cap](https://github.com/tiagozip/cap): API endpoint including the site key and the secret key; the widget script and WASM / HashWX solver URLs default to jsDelivr (`@cap.js/wasm@latest`) and can be replaced with self-hosted URLs on the verification page, while clearing them falls back to the defaults.
- GeeTest v4: Captcha ID and Captcha Key verified server-side.
- A successful verification resets only the rate-limit bucket that triggered it; without a provider the request is rejected as before.
- Uploads pre-check the rate limiter first, so verification completes before the file starts uploading instead of uploading twice.
