# Changelog

## 2.27.0 (2027-01-01)

### Features

* The console now supports partial refresh: switching sidebar pages within the admin or user workspace replaces only the right-hand content area while the sidebar and topbar stay mounted; the page title, topbar title / subtitle, active nav item, and Admin / User switch update in place, and the sidebar brand and account block are redrawn only when site or account info changes.
* Loading, error, and not-found states also render partially; switching between the Admin and User workspaces still rebuilds the shell as needed.

### Bug Fixes

* Fixed the sidebar navigation jumping back to the top after switching console pages, so clicking a menu item near the bottom no longer resets the nav scroll position when there are many items or a short viewport.

## 2.26.0 (2026-12-31)

### Features

* The admin **File management** page now has a **User nickname** column and an owner filter (All / Administrator / Guest / Regular user): the built-in administrator shows the current administrator username, regular users and administrator-role accounts show their usernames, and guests show `—`; keyword search matches owner, nickname / username, filename, and code.
* Files uploaded by a regular account with the administrator role are now also labelled **管理员** in the owner column and match the **Administrator** filter and search.
* The code column now uses a clickable code badge with a trailing copy icon; the actions column keeps only the review-download and delete buttons for active files.
* Added administrator review download: active files can be downloaded as the original file or text content (text as `.txt`) without consuming retrieval quota, decrementing the remaining count, or creating a retrieval record; state is revalidated on click, and expired, exhausted, or deleted files are rejected.

### Bug Fixes

* The delete and review-download buttons are now 33×33 square icon buttons matching the height of the former code button, keeping the actions column aligned.

## 2.25.0 (2026-12-29)

### Features

* Added the **Share page explanation** (`page_explain`) below the card on both retrieve and send pages, preserving line breaks and hiding when empty; `/api/v1/config` now exposes `page_explain` alongside the compatible `explain` field, with admin hints and documentation updated.
* Site announcements now support safe HTML: bold title and body on separate lines, sanitized with a DOMPurify whitelist (paragraphs, emphasis, lists, links, inline code, etc.; scripts and inline styles removed; links open in a new tab with `rel="noopener noreferrer"`), compact typography, and a longer 10-second display time.
* The admin **WASM solver URL** and **HashWX solver URL** fields now default to working jsDelivr URLs (`@cap.js/wasm@latest`), remain editable, and fall back to the defaults when left or cleared empty; public config and CSP allow the default origin.
* Captcha verification now runs before uploads: a new `GET /captcha/precheck` endpoint lets the send page and console call `QingyuCaptcha.ensure('upload')` before submitting; when the upload rate limit is already reached, verification completes first and the file uploads once afterwards instead of uploading the full file and re-uploading after verification.
* Presigned uploads now consume the upload limiter once per upload (at presign init; the proxy PUT and confirm for that session no longer re-check or charge it), avoiding double quota use and mid-upload 423 challenges at the limit boundary.

### Bug Fixes

* Fixed the missing gap between the **Send files** and **Send text** segmented buttons on the send page.
* Fixed the off-center Cap widget inside the verification dialog (its internal fixed 260px width sat left-aligned in the 300px area), and tuned share-page explanation/upload card typography (10.5px disclaimer, 12.5px upload prompt, 11px description, 48px icon) so long text renders fully without horizontal overflow.

## 2.24.0 (2026-12-28)

### Features

* Verification policy dependencies: with no enabled OAuth provider, OAuth login / auto-registration / auto-link by email are locked off with a reason hint; the backend rejects explicit enabling and returns effective off values in admin settings, public config, and the overview; the registration master switch, email switches, and password login (when it is the only method) update live; STARTTLS and SSL are mutually exclusive; new OAuth providers require Client Secret.
* The Quota policy page disables guest upload / download inputs with a reason when the corresponding guest flow is closed (keeping saved values); the storage share time limit follows and clamps to the storage hard limit.
* Rebuilt the profile **Third-party bindings** card with dedicated provider rows (initial mark, name, status, truncated email, action button), an **已绑定 x / y** count, and a **未配置服务商** empty state; fixes badge wrapping and layout breakage with mobile and dark/light support.
* Restored the `show_admin_addr` display gate on the homepage top-right console entry; authenticated users now go to the personal overview `/console/#/user/overview`, guests go to login, the send page keeps `?next=send`, and the link updates reactively on in-app navigation to the send page.

### Bug Fixes

* Fixed the inability to re-enable password login on the Verification policy page when it was stored off with no other login method, with a clear no-login-method hint.
* Fixed theme patches failing to apply in Linux / Docker builds due to CRLF line endings; all theme patches are LF and apply in Dockerfile order with a passing frontend build.

## 2.23.0 (2026-12-27)

### Features

* Added a **Quota policy** page under **Site configuration** to configure guest quotas and logged-in user default quotas separately; two cards show daily upload / download bytes and counts, lifetime download bytes, and storage space, taking effect immediately on save.
* Added guest daily upload / download bytes and count quotas (`guest_daily_*`), tracked per source IP with IPv6 grouped by `/64` and reset each natural day (UTC+8); exceeding a limit returns `429 QUOTA_EXCEEDED` with a clear message and never affects logged-in users or administrators.
* Added the `guest_daily_usage` table for guest daily usage with automatic startup migration; guest quotas use atomic reservations with release on failure, preventing concurrent overshoot and not consuming count quota on failed requests.
* Removed the quota section from **Verification policy**, leaving access, registration, login methods, sessions, and rate limits; documented guest and logged-in user quotas.

## 2.22.0 (2026-12-26)

### Features

* Added GitHub Release update detection in the admin console: opening the admin console checks the latest `qingyu-org/Share` version and shows a dismissible, site-styled lightweight notice when newer; **System configuration → Version update** supports manual checks and opening the Release.
* Update results cache server-side for 6 hours (failures 5 minutes), coalesce concurrent checks into one upstream request, use the `releases/latest` redirect to avoid anonymous GitHub API rate limits, and degrade silently without affecting the admin console.
* Changed the default console landing to **User workspace → User overview**; administrators switch to the admin console via **Admin** at the top; explicit admin routes remain valid.

### Bug Fixes

* Shared update checks isolate leader and waiter cancellation so canceling one request does not affect other administrators or start extra upstream requests.
* Manual update checks show a clear toast on 401 / network errors; automatic checks use a silent auth mode and never clear the current session.
* Version comparison supports arbitrary-length versions and prerelease identifiers; dismissing the update notice still works when browser storage is unavailable.

## 2.21.0 (2026-12-26)

### Features

* Added a read-only Admin **Access log** page listing storage uploads and retrieval downloads with IP, file, and status; active files offer quick download, while expired, exhausted, or deleted files show a grey disabled button.
* Reorganized the admin menu into Operations overview, Log audit, Site configuration, and Login verification: Site appearance combines site info, public appearance, announcements, footer links, and custom CSS / JS; System log, Access log, and Retention policy are separate pages without top tabs; Access control and IP blacklist are split.
* User menu now groups User space (Overview, Quick upload, My files, Operation log) and Personal center (Profile); Operation log shows only the user's own actions, including OAuth binding.
* Added `storage_hard_days` (default 60 days) hard storage ceiling: count-based shares are cleaned at the ceiling even if never downloaded. Removed renewal window / cooldown; renewal days only need to fit the hard ceiling, and renewal refreshes the ceiling from the renewal moment while capping the resulting expiry.
* Sidebar menu items no longer stretch when the viewport is tall; global scrollbars are 6px and follow light/dark themes; increased spacing below the admin overview storage progress bar.

### Bug Fixes

* Startup migration trims and backfills hard ceilings only for legacy rows lacking one, preserving new 60-day shares.
* User and admin renewals (`extend_24h` / `extend_7d`) share hard-ceiling validation, preventing pre-accumulation or expiry beyond the ceiling.
* Access logs track an immutable file ID so reusing a share code never makes old logs point at a new file; legacy logs without an ID keep quick download disabled.
* Access-log quick download revalidates file state at click time and rejects expired, exhausted, over-ceiling, or deleted files.
* Renewal modals and the storage policy form constrain renewal days to the current hard ceiling, updating constraints live when the ceiling changes.
* Restored user file rename and renewal modals; included the user's own OAuth binding events in Operation log.

## 2.20.0 (2026-12-26)

### Features

* User accounts are now permanent: account expiry, expiry blocking, and account renewal UI / endpoints / config were removed, and migration clears legacy `expire_at` and renewal timestamps; file shares keep finite expiry, retrieval counts, and file renewal.
* Email auth switches default to off: `email_login_enabled`, `email_register_verify`, and `email_code_login_enabled` stay forced off and cannot be enabled until SMTP is configured and tested; losing SMTP verification persists them off, and public auth config exposes effective values.
* Login / registration buttons sync with backend switches; the built-in administrator can bind / unbind OAuth accounts from the user profile and sign into the admin console through a bound OAuth account.
* Removed **Profile** from the admin menu; old links redirect to the user profile.
* Long table cells truncate with ellipsis and show full content in a hover tooltip; key columns such as time, status, size, IP / region, and actions stay on one line.
* Public homepage top-right actions use square icon + text buttons (Login / Console, language, Light / Dark).
* File renewal settings moved to **Storage → Upload and retrieval policy**.

### Bug Fixes

* Fixed side-by-side form field alignment when only one column has helper text or a label wraps.
* Fixed sidebar overflow in short windows and the mobile drawer with an independently scrollable nav area.
* Updated user / admin list columns and removed account expiry and renewal actions.
* Migration now uses the same config parsing and SMTP signature algorithm as runtime to avoid differences on legacy string switches.

## 2.19.0 (2026-12-25)

### Features

* Added a **Site customization** admin page for custom CSS, custom JS (up to 256 KB each), ICP filing number, public security filing number, personal homepage, and personal blog footer links.
* Footer links are rendered only when configured; when all four are empty no footer is shown. Public pages (home, upload/send, retrieve, etc.) receive the footer server-side in both light and dark themes.
* Custom CSS / JS use versioned URLs `/site/custom.css?v=<hash>` and `/site/custom.js?v=<hash>`: CSS loads render-blocking in `<head>` before first paint, JS loads with `defer` after page scripts; matching versions are cached long-term as immutable, with ETag / 304 support while HTML stays no-cache.
* Only when custom CSS is configured does the console CSP relax style-src / font-src to https:; script-src / connect-src stay same-origin. Added /console/?safe=1 recovery mode to skip custom code.
* Default console and public fonts now use system font stacks only; non-system candidates such as LXGW WenKai, Noto Sans SC, and JetBrains Mono were removed.

### Bug Fixes

* Side-by-side cards now stretch to the tallest card in each row (admin overview, profile, system overview, etc.).
* Switches now use a pill track with a centered circular knob.
* On ultra-wide screens, console content and the topbar are centered in the right main area at a 1500px maximum width.
* Updated docs for site customization, footer links, caching, and font behavior.

## 2.18.0 (2026-12-25)

### Features

* Console layout and navigation restructure: unified 16px spacing and control heights; added a light/dark toggle beside Refresh and moved Site / Logout to the top-right; four-character menu labels grouped into Operations, Site configuration, Login verification, Security, System, and Personal, with ip2region renamed to Geo resolution.
* Split settings into dedicated pages for site appearance, login policy, email service, OAuth providers, human verification, access control, and storage; legacy routes redirect; fixed sticky topbar/section navigation being obscured while scrolling.
* Redesigned the profile page (account summary + 2×2 cards); admin account name and password management live in Personal → Profile while the admin identity stays bound to the built-in admin account.
* Added System overview and Log audit pages: overview shows version, runtime, SQLite, storage, ip2region, CAPTCHA, log cleanup state and background tasks; audit filters by kind, status, keyword, IP, region, and date range.
* Audit logs default to 90-day retention (1-3650 configurable), with hourly batched cleanup, immediate cleanup on policy save, and persisted cleanup state.
* Optional Redis integration via `REDIS_URL` and related environment variables or the console, reusing `config:auth` / `config:public` / `ratelimit:*` keys; failures degrade to in-process rate limits and uncached reads, with status shown in System overview.
* Removed local file sharing (admin UI, `/admin/local/*` endpoints, service code, tests, docs); legacy local-ref rows remain for audit but are immediately retired with a removal notice.
* Removed Recent activity from the admin overview, matched the 7-day regions and storage overview card heights, and used more tags/cards for status information.
* Updated docs for the new menu paths, Redis configuration, and 90-day log retention.

### Bug Fixes

* Fixed zero card spacing, upload page input/select height and baseline alignment, rounded styling, and sticky navigation overlap.
* Fixed the hardcoded 30-day retention text on user records and partial settings forms potentially overwriting fields they did not submit.

## 2.17.0 (2026-12-25)

### Features

* Embedded official ip2region IPv4/IPv6 databases: every build downloads the latest XDB files and embeds them, so no runtime download is needed; added local-network/reserved classification and region tags, fixing Reserved and IPv6 region display.
* Human verification after rate limits: configure self-hosted Cap or GeeTest v4; a successful verification resets only the triggering rate-limit bucket. Added admin settings and CSP handling, with a matching paper-style verification card.
* Upgraded the public 2024 theme with a hand-drawn paper journal style: unified light/neutral-black dark modes, shared theme preference with the console, equal-height top-right controls, fixed rounded borders and corner backgrounds, compact right-aligned retrieval keypad, and send/retrieve micro-interactions.
* Retrieval code type is configurable as letters+digits or digits only: generation, retrieval input validation, and screen-keypad letter switching follow the setting, and the backend validates code format accordingly.
* Registration is off by default with clear prerequisites: master switch, email-code registration, OAuth auto-registration, and configurable registration rate limits.
* Redesigned console overview: 7-day activity trend, 7-day top regions, access/protection status, rate-limit/IP blacklist/log retention info, and storage overview; added IP/region tags to log and file lists.
* Editable WeAvatar avatar with initial-letter fallback; only the 2024 theme remains, removing the 2023 theme build and selection.

### Bug Fixes

* Fixed the light theme background staying dark on dark systems, the console turning dark after clicking login, and the theme toggle requiring a second click.
* Fixed rounded card corner background bleed and the retrieval keypad toggle's stray arrow and alignment offset.
* Fixed missing registration availability notices and CSP blocking avatar image error fallback.

## 2.16.0 (2026-12-23)

### Features

* Added an admin "Announcements & Storage" advanced settings page for site notices, SEO keywords, public background/overlay, robots.txt, public console entry visibility, S3 / WebDAV / OneDrive / OpenDAL backend configuration, and MCP token/endpoint settings.
* Expanded the admin menu so announcement, appearance, storage, and MCP configuration no longer depend on the legacy theme admin.

## 2.15.0 (2026-12-23)


### Bug Fixes

* Public-site login, the top-right console entry, and legacy theme admin routes now open the unified console: admins land in the admin view with the 管理 / 用户 switch, regular users land in the user view, and the login page exposes OAuth2.0 and email authentication.
* Theme build assets now report the current release as their frontend version instead of the stale upstream 2.4.0 and old commit hash.

## 2.14.0 (2026-12-23)


### Features

* Added an admin-only 管理 / 用户 workspace switch at the top-left of the console with per-view route memory; regular users cannot see or access the admin view.
* Completed user settings with account renewal, an email-code reset link, and logout-all-devices; users can rename, renew, and delete their own shares.
* Added OAuth2.0, email registration, and email-code login actions to auth pages; email authentication requires configured and tested SMTP and is suspended after SMTP changes until retested.
* Unified branding as 清羽分享 / QingyuShare, removed FileCodeBox and upstream branding remnants, and rewrote built theme assets during Docker builds.

### Bug Fixes

* Passwords reject whitespace; configuration updates are serialized to prevent lost updates and SMTP verification races.
* Session reset now increments `token_version` atomically; fixed S3 text-share links breaking after rename.

## 2.13.0 (2026-12-22)


### Features

* Disabled forever shares and near-unlimited downloads with hard 100-download / 30-day caps and legacy-data migration; account and file renewal now require password verification with renewal windows, cooldowns, and absolute caps; cookies and JWTs enforce current session lifetimes.
* Added persistent automatic IP failure blacklisting, admin IP/CIDR blacklist maintenance, and configurable rate limits.
* Added admin-configurable default expiry mode/value, file-renewal days, unfinished upload retention, and rate limits; fixed default user validity consistency and built-in admin personal usage/file ownership.
* Admin file management can search by responsible owner; the console gained a top-left Personal Space / Admin Console workspace switch with route memory and polished personal pages.

### Bug Fixes

* Fixed legacy shares bypassing new caps after upgrade, admin renewals rolling forward from the action time, successful metadata previews escalating to IP blacklisting, presigned uploads ignoring retention settings, and built-in admin lifetime download totals staying zero.
* Fixed shorter session policies leaving older built-in admin tokens valid for their original lifetime and normalized inconsistent default configuration values.

## 2.12.0 (2026-12-22)

### Features

* Added SHA-256 file content deduplication with `ref_cnt` across regular, chunked, presigned proxy, and presigned direct uploads; physical files are removed only after the last reference disappears.
* Added unified username / email + password login on the public theme so regular users can sign in and upload with clear admin boundaries.
* Redesigned the first-run setup page and success page with consistent responsive layouts and the admin account shown after setup.
* Added the QingyuShare brand icon for docs, console, and themes; rewrote the Chinese and English READMEs.

### Bug Fixes

* Fixed the public login only accepting a password, which prevented regular users from signing in after setup.
* Fixed the narrow admin-account panel and width mismatch on the setup page.
* Hardened atomic email code consumption, guest chunk session isolation, and cross-user / admin authorization regression coverage.

## [Unreleased]

<!-- Current release: 2.17.0 x-release-please-version -->

### Added

- Added a global storage capacity limit with concurrency-safe reservations for regular, chunked, presigned, and admin file uploads.
- Added the storage reservation migration and stale upload cleanup so failed, cancelled, or expired uploads release reserved capacity.
