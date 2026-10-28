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
- Auth & site settings: branding, login methods, SMTP, default quotas, renewal policy, log retention, ip2region.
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

The callback exchanges a one-time ticket for a JWT, so the long-lived token never appears in the address bar.

## Quotas and expiry

User-level quota values mean:

- `NULL`: follow the global default.
- `0`: unlimited.
- `>0`: explicit limit.

Daily usage is counted per natural day (UTC+8). Expired accounts can still sign in to view the console and renew, but uploads/downloads are rejected.

## Audit and IP region

Uploads, downloads, logins, registrations, renewals and admin actions are written to `access_logs`, retained for 30 days by default (`log_retention_days`). Each record includes user, file, size, IP, User-Agent and region.

IP regions use the ip2region v4 xdb database:

- Downloaded automatically from jsDelivr to `data/ip2region.xdb` when missing.
- Can be updated manually under **System → IP database**, or pointed at an internal mirror via `ip2region_download_url`.
- Failure to download never blocks uploads/downloads; only the region field is empty.
- The reader currently supports IPv4.
