# Security Settings

QingyuShare provides multiple layers of security mechanisms to protect your file sharing service. This document explains how to properly configure security options to ensure secure system operation.

## Admin Password

### First-Run Setup

::: danger Important Security Warning
QingyuShare does not ship with a default admin password. Open the site in your browser on first run and set the admin password on the setup page.
:::

Change the admin password through the console:

1. Open `/console/` and sign in with your admin account
2. Switch to the **User** workspace and open **Personal → Profile** from the sidebar
3. Use **Password security** with the current and new password (the admin account name is under **Admin account name**; the admin identity always stays bound to the built-in admin account)

The admin password is stored as a scrypt hash. Changing it rotates the JWT secret, so every admin and user session is invalidated immediately. Do not write a plaintext password to the database.

### Password Security Recommendations

- Use a strong password with at least 16 characters
- Include uppercase and lowercase letters, numbers, and special characters
- Avoid common words or personal information
- Change password regularly

### Hide Admin Entry

By default, the admin panel entry is hidden. You can control whether to show the admin entry on the homepage via the `show_admin_addr` configuration:

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `show_admin_addr` | int | `0` | Show admin entry (1=show, 0=hide) |

::: tip Recommendation
For public services, it's recommended to keep `show_admin_addr` at `0` and access the console directly via `/console/`.
:::

## IP Rate Limiting

QingyuShare has built-in IP-based rate limiting mechanisms to effectively prevent abuse and attacks.

### Upload Rate Limiting

Limit the number of uploads from a single IP within a specified time:

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `upload_minute` | int | `1` | Upload limit time window (minutes) |
| `upload_count` | int | `10` | Maximum uploads allowed within the time window |

**How it works:**
- System records upload requests from each IP
- When an IP's upload count reaches `upload_count` within `upload_minute` minutes
- Subsequent upload requests from that IP will be rejected with HTTP 423 error
- Counter resets after the time window expires

**Configuration examples:**

```jsonc
# Relaxed configuration: Max 20 uploads in 5 minutes
{
    "upload_minute": 5,
    "upload_count": 20
}

# Strict configuration: Max 3 uploads in 1 minute
{
    "upload_minute": 1,
    "upload_count": 3
}
```


### Error Rate Limiting

Limit the number of error attempts from a single IP to prevent brute-force attacks on extraction codes:

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `error_minute` | int | `1` | Error limit time window (minutes) |
| `error_count` | int | `10` | Maximum errors allowed within the time window |

**How it works:**
- When a user enters an incorrect extraction code, the system records the error count for that IP
- When error count reaches `error_count`, that IP will be temporarily locked
- Lock duration is `error_minute` minutes
- During lockout, all extraction requests from that IP will be rejected

**Configuration example:**

```jsonc
# Anti-brute-force configuration: Max 3 errors in 5 minutes
{
    "error_minute": 5,
    "error_count": 3
}
```

::: warning Note
The default allows up to 10 errors per IP each minute. Public services can tighten this limit while accounting for users behind shared network addresses.
:::

### Login and Account Protection

- **Password login**: at most 5 failed attempts per IP per 15 minutes (`login_count` / `login_minute`); successful logins do not consume the budget.
- **Account lockout**: 5 consecutive failures lock the account for 15 minutes. Successful login, email-code login, or an admin password reset unlocks it; admins can also click **Unlock** in the user list.
- **Registration and codes**: registration, email codes, password reset and OAuth entry points have separate per-IP limits (5/hour, 10/hour, 5/hour, 20/10 minutes).
- **IPv6**: rate limit keys are collapsed to the /64 prefix, so rotating addresses inside one network cannot bypass them.
- **Sessions**: console sessions live in the `fcb_session` cookie (`HttpOnly; SameSite=Lax`); cookie-authenticated writes are checked against `Origin` / `Sec-Fetch-Site`.

See [Accounts and permissions](/en/guide/account) for details.

## Upload Restrictions

### File Size Limit

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `upload_size` | int | `10485760` | Maximum single file upload size (bytes), default 10MB |
| `open_upload` | int | `1` | Enable upload functionality (1=enabled, 0=disabled) |

**Common size conversions:**
- 10MB = 10 * 1024 * 1024 = `10485760`
- 50MB = 50 * 1024 * 1024 = `52428800`
- 100MB = 100 * 1024 * 1024 = `104857600`
- 1GB = 1024 * 1024 * 1024 = `1073741824`

### File Expiration Settings

Through file expiration mechanisms, you can automatically clean up expired files, reducing storage usage and security risks:

| Setting | Type | Default | Description |
|---------|------|---------|-------------|
| `expire_style` | list | `["day","hour","minute","count"]` | Available expiration methods |
| `max_save_seconds` | int | `604800` | Maximum single-share lifetime (seconds), 1 hour to 30 days |
| `storage_hard_days` | int | `60` | Hard storage lifetime ceiling in days; files are always cleaned after it, including undownloaded count shares |

**Expiration methods explained:**
- `day` - Expire by days
- `hour` - Expire by hours
- `minute` - Expire by minutes
- `forever` - Never expire (requires alphanumeric extraction code)
- `count` - Expire by download count

**Security recommendations:**

For public services, it's recommended to:
1. Remove the `forever` option to avoid permanent file storage
2. Set `max_save_seconds` to limit maximum retention time
3. Prefer using `count` method for automatic deletion after download

```jsonc
# Recommended configuration for public services
{
    "expire_style": ["hour", "minute", "count"],
    "max_save_seconds": 86400  # Max retention 1 day
}
```

### Disable Upload Functionality

In some cases, you may need to temporarily disable upload functionality:

```jsonc
{
    "open_upload": 0  # Disable upload functionality
}
```

## Reverse Proxy Security Configuration

In production environments, Nginx or other reverse proxy servers are typically used. Here are security configuration recommendations:

### Nginx Configuration Example

```nginx
server {
    listen 80;
    server_name your-domain.com;
    
    # Force HTTPS redirect
    return 301 https://$server_name$request_uri;
}

server {
    listen 443 ssl http2;
    server_name your-domain.com;
    
    # SSL certificate configuration
    ssl_certificate /path/to/cert.pem;
    ssl_certificate_key /path/to/key.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_ciphers ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-GCM-SHA256;
    ssl_prefer_server_ciphers on;
    
    # Security headers
    add_header X-Frame-Options "SAMEORIGIN" always;
    add_header X-Content-Type-Options "nosniff" always;
    add_header X-XSS-Protection "1; mode=block" always;
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;
    
    # Limit request body size (match upload_size configuration)
    client_max_body_size 100M;
    
    # Pass real IP
    location / {
        proxy_pass http://127.0.0.1:12345;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
    
    # Static resource caching
    location /assets {
        proxy_pass http://127.0.0.1:12345;
        proxy_cache_valid 200 7d;
        add_header Cache-Control "public, max-age=604800";
    }
}
```

### Key Security Configuration Notes

**1. Pass Real IP**

QingyuShare only reads forwarding headers when the direct peer is a trusted proxy; otherwise it always uses the peer address, so clients cannot spoof `X-Forwarded-For` to bypass rate limits. Two ways to trust a proxy:

- Docker: set `FORWARDED_ALLOW_IPS` to the proxy network;
- Source deployment: add the proxy to `trusted_proxies` under **Login verification → Login policy**.

The reverse proxy should send:

```nginx
proxy_set_header Host $host;
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
proxy_set_header X-Forwarded-Proto $scheme;
```

`X-Forwarded-Proto` determines whether the session cookie gets `Secure`.

**1.1 Public site URL**

Behind a domain or reverse proxy, set **Public site URL** under **Site configuration → Site appearance** (for example `https://files.example.com`). OAuth callback URLs are then derived from that setting instead of the request Host header.

**2. Request Body Size Limit**

Nginx's `client_max_body_size` should match or be slightly larger than QingyuShare's `upload_size` configuration:

```nginx
client_max_body_size 100M;  # Allow max 100MB uploads
```

**3. HTTPS Encryption**

It's strongly recommended to enable HTTPS in production environments:
- Protect uploaded file content
- Protect admin login credentials
- Prevent man-in-the-middle attacks

### Caddy Configuration Example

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

## Security Checklist

Before deploying QingyuShare, confirm the following security configurations:

- [ ] Completed first-run setup and set the admin password (no default password exists)
- [ ] Hidden admin entry `show_admin_addr: 0`
- [ ] Configured appropriate upload rate limiting
- [ ] Configured error rate limiting to prevent brute-force attacks
- [ ] Set reasonable file size limits
- [ ] Configured file expiration policy
- [ ] Enabled HTTPS encryption
- [ ] Reverse proxy passes Host, X-Forwarded-Proto and the real IP
- [ ] Set `FORWARDED_ALLOW_IPS` or `trusted_proxies`
- [ ] Filled in **Public site URL** (required when using OAuth)
- [ ] Prefer guest uploads off, or set a global `storage_limit`

## Recommended Security Configurations

### Public Service Configuration

```jsonc
{
    "show_admin_addr": 0,
    "upload_size": 10485760,           # 10MB
    "upload_minute": 1,
    "upload_count": 5,
    "error_minute": 5,
    "error_count": 3,
    "expire_style": ["hour", "minute", "count"],
    "max_save_seconds": 86400,        # Max 1 day
    "open_upload": 0,                  # no guest uploads
    "download_require_login": 0        # guests can download with a code
}
```

The admin password is not part of the config file; change it in the **User** workspace under **Personal → Profile → Password security**.

### Internal Service Configuration

```jsonc
{
    "show_admin_addr": 1,
    "upload_size": 104857600,          # 100MB
    "upload_minute": 5,
    "upload_count": 50,
    "error_minute": 1,
    "error_count": 5,
    "expire_style": ["day", "hour", "forever"],
    "max_save_seconds": 0,            # No limit
    "open_upload": 1
}
```

## Next Steps

- [Configuration Guide](/en/guide/configuration) - Learn about all configuration options
- [Storage Configuration](/en/guide/storage) - Configure secure storage backends
- [File Sharing](/en/guide/share) - Learn about file sharing features
