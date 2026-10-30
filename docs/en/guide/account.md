# Accounts and permissions

The unified console is available at `/console/`. Admins and regular users share one interface; admins can switch between **Admin** and **User** from the top-left corner.

## Recommended policy

The recommended combination is **login required to upload, guest downloads allowed**:

- `open_upload=0`: only authenticated users (regular users or admins) can upload.
- `download_require_login=0`: anyone with a pickup code can download.
- Set `open_upload=1` to restore guest uploads.

Both switches live under **Admin → Auth & Site → Access**.

## User center

Users can view daily and lifetime upload/download traffic and counts, held files, expiry and one-click renewal, recent records, and manage their own shares. Renewal is capped by `max_user_valid_days`; once the cap is reached the API returns 409.

## Admin console

The admin console includes:

- Overview: users, files, today's uploads/downloads, guest traffic, top regions, recent activity.
- User management: create, edit, disable, renew, reset password, force logout, delete, per-user daily quota overrides.
- Files and audit logs with IP/region filtering.
- Auth & site settings: branding, public site URL, login methods, SMTP, default quotas, renewal policy, log retention, ip2region.
- OAuth2 providers (authorization code flow) for your own SSO.
- System page: storage, ip2region status/update, admin password.

## Registration requirements

Registration can only be enabled when at least one valid method exists:

1. SMTP is enabled and email-code verification is on, or
2. OAuth registration is enabled with at least one enabled provider.

Otherwise saving auth settings returns 400. When SMTP is missing, the email registration endpoint is rejected and only OAuth registration is offered.

## OAuth2 callback

Register this callback URL in your SSO application:

```
https://your-domain/auth/oauth/callback
```

Set **Public site URL** (`public_url`) under Auth & Site so the callback is derived from configuration rather than the request Host header. Without it the request host is used, matching older deployments.

The callback exchanges a one-time ticket for a session, so the long-lived token never appears in the address bar.

## Quotas and expiry

User-level quota values mean:

- `NULL`: follow the global default.
- `0`: unlimited.
- `>0`: explicit limit.

Daily usage is counted per natural day (UTC+8). Expired accounts can still sign in to view the console and renew, but uploads/downloads are rejected.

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

Uploads, downloads, logins, registrations, renewals and admin actions are written to `access_logs`, retained for 30 days by default (`log_retention_days`). Each record includes user, file, size, IP, User-Agent and region.

IP regions use the ip2region v4 xdb database:

- Downloaded automatically from jsDelivr to `data/ip2region.xdb` when missing.
- Can be updated manually under **System → IP database**, or pointed at an internal mirror via `ip2region_download_url`.
- Failure to download never blocks uploads/downloads; only the region field is empty.
- The reader currently supports IPv4.
