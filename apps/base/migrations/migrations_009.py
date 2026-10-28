"""账户体系、配额与审计日志表。

真实部署的 schema 全部由迁移建立；Tortoise 的模型定义仅用于测试里的
``generate_schemas``。因此这里必须与 ``apps.base.models`` 中的新模型逐列对齐。
"""

from tortoise import connections


CREATE_TABLES_SQL = """
CREATE TABLE IF NOT EXISTS app_users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    username VARCHAR(64) NOT NULL UNIQUE,
    email VARCHAR(255),
    password_hash VARCHAR(255),
    role VARCHAR(16) NOT NULL DEFAULT 'user',
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    must_change_password INTEGER NOT NULL DEFAULT 0,
    expire_at DATETIME,
    daily_upload_bytes BIGINT,
    daily_download_bytes BIGINT,
    daily_upload_count INTEGER,
    daily_download_count INTEGER,
    upload_bytes_total BIGINT NOT NULL DEFAULT 0,
    download_bytes_total BIGINT NOT NULL DEFAULT 0,
    upload_count_total BIGINT NOT NULL DEFAULT 0,
    download_count_total BIGINT NOT NULL DEFAULT 0,
    token_version INTEGER NOT NULL DEFAULT 0,
    remark VARCHAR(500),
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    last_login_at DATETIME,
    last_login_ip VARCHAR(64),
    last_login_region VARCHAR(255),
    register_ip VARCHAR(64),
    register_region VARCHAR(255)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_app_users_email_unique ON app_users (email);
CREATE INDEX IF NOT EXISTS idx_app_users_role ON app_users (role);
CREATE INDEX IF NOT EXISTS idx_app_users_status ON app_users (status);
CREATE INDEX IF NOT EXISTS idx_app_users_expire_at ON app_users (expire_at);

CREATE TABLE IF NOT EXISTS daily_usage (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    day DATE NOT NULL,
    upload_bytes BIGINT NOT NULL DEFAULT 0,
    download_bytes BIGINT NOT NULL DEFAULT 0,
    upload_count INTEGER NOT NULL DEFAULT 0,
    download_count INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_daily_usage_user_day ON daily_usage (user_id, day);
CREATE INDEX IF NOT EXISTS idx_daily_usage_day ON daily_usage (day);

CREATE TABLE IF NOT EXISTS access_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    kind VARCHAR(24) NOT NULL,
    user_id INTEGER,
    username VARCHAR(64),
    file_code VARCHAR(255),
    file_name VARCHAR(255),
    file_size BIGINT NOT NULL DEFAULT 0,
    file_type VARCHAR(32),
    ip VARCHAR(64),
    region VARCHAR(255),
    user_agent VARCHAR(255),
    status VARCHAR(16) NOT NULL DEFAULT 'ok',
    detail VARCHAR(1000),
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_access_logs_created_at ON access_logs (created_at);
CREATE INDEX IF NOT EXISTS idx_access_logs_kind ON access_logs (kind);
CREATE INDEX IF NOT EXISTS idx_access_logs_user_id ON access_logs (user_id);
CREATE INDEX IF NOT EXISTS idx_access_logs_username ON access_logs (username);
CREATE INDEX IF NOT EXISTS idx_access_logs_file_code ON access_logs (file_code);
CREATE INDEX IF NOT EXISTS idx_access_logs_ip ON access_logs (ip);

CREATE TABLE IF NOT EXISTS email_codes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    email VARCHAR(255) NOT NULL,
    code_hash VARCHAR(128) NOT NULL,
    purpose VARCHAR(24) NOT NULL DEFAULT 'register',
    expires_at DATETIME NOT NULL,
    used INTEGER NOT NULL DEFAULT 0,
    attempts INTEGER NOT NULL DEFAULT 0,
    ip VARCHAR(64),
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_email_codes_email ON email_codes (email);
CREATE INDEX IF NOT EXISTS idx_email_codes_purpose ON email_codes (purpose);
CREATE INDEX IF NOT EXISTS idx_email_codes_expires_at ON email_codes (expires_at);

CREATE TABLE IF NOT EXISTS oauth_providers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    slug VARCHAR(32) NOT NULL UNIQUE,
    name VARCHAR(64) NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 0,
    client_id VARCHAR(255) NOT NULL DEFAULT '',
    client_secret VARCHAR(512) NOT NULL DEFAULT '',
    auth_url VARCHAR(512) NOT NULL DEFAULT '',
    token_url VARCHAR(512) NOT NULL DEFAULT '',
    userinfo_url VARCHAR(512) NOT NULL DEFAULT '',
    scopes VARCHAR(255) NOT NULL DEFAULT 'openid profile email',
    id_field VARCHAR(64) NOT NULL DEFAULT 'sub',
    email_field VARCHAR(64) NOT NULL DEFAULT 'email',
    name_field VARCHAR(64) NOT NULL DEFAULT 'name',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oauth_providers_slug ON oauth_providers (slug);

CREATE TABLE IF NOT EXISTS oauth_accounts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider_id INTEGER NOT NULL,
    subject VARCHAR(255) NOT NULL,
    user_id INTEGER NOT NULL,
    email VARCHAR(255),
    created_at DATETIME NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_oauth_accounts_provider_subject
    ON oauth_accounts (provider_id, subject);
CREATE INDEX IF NOT EXISTS idx_oauth_accounts_user_id ON oauth_accounts (user_id);

CREATE TABLE IF NOT EXISTS oauth_states (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    state VARCHAR(128) NOT NULL UNIQUE,
    provider_id INTEGER NOT NULL,
    mode VARCHAR(16) NOT NULL DEFAULT 'login',
    user_id INTEGER,
    expires_at DATETIME NOT NULL,
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oauth_states_state ON oauth_states (state);
CREATE INDEX IF NOT EXISTS idx_oauth_states_expires_at ON oauth_states (expires_at);

CREATE TABLE IF NOT EXISTS auth_tickets (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ticket_hash VARCHAR(128) NOT NULL UNIQUE,
    user_id INTEGER NOT NULL,
    expires_at DATETIME NOT NULL,
    used INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_auth_tickets_hash ON auth_tickets (ticket_hash);
CREATE INDEX IF NOT EXISTS idx_auth_tickets_expires_at ON auth_tickets (expires_at);
"""


async def _column_exists(conn, table: str, column: str) -> bool:
    rows = await conn.execute_query_dict(f"PRAGMA table_info({table})")
    return any(str(row.get("name")) == column for row in rows)


async def migrate():
    conn = connections.get("default")
    await conn.execute_script(CREATE_TABLES_SQL)

    # 为存量分享/上传会话补充归属列。SQLite 的 ADD COLUMN 不支持 IF NOT EXISTS，
    # 先查 pragma 再执行，重复启动也安全。
    for table in ("filecodes", "uploadchunk", "presignuploadsession"):
        try:
            if not await _column_exists(conn, table, "owner_id"):
                await conn.execute_script(
                    f"ALTER TABLE {table} ADD COLUMN owner_id INTEGER"
                )
        except Exception:
            # 非 SQLite 方言或表尚未创建：交给后续版本处理，不阻断启动。
            pass

    await conn.execute_script(
        """
        CREATE INDEX IF NOT EXISTS idx_filecodes_owner_id ON filecodes (owner_id);
        CREATE INDEX IF NOT EXISTS idx_uploadchunk_owner_id ON uploadchunk (owner_id);
        CREATE INDEX IF NOT EXISTS idx_presign_owner_id
            ON presignuploadsession (owner_id);
        """
    )
