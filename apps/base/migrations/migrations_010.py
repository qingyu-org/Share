"""登录失败锁定：记录连续失败次数与解锁时间。

真实部署的 schema 由迁移建立；测试走 Tortoise ``generate_schemas``，
因此这里必须与 ``apps.base.models.User`` 的字段保持一致。
"""

from tortoise import connections


async def _column_exists(conn, table: str, column: str) -> bool:
    rows = await conn.execute_query_dict(f"PRAGMA table_info({table})")
    return any(str(row.get("name")) == column for row in rows)


async def migrate():
    conn = connections.get("default")
    try:
        if not await _column_exists(conn, "app_users", "failed_login_count"):
            await conn.execute_script(
                "ALTER TABLE app_users "
                "ADD COLUMN failed_login_count INTEGER NOT NULL DEFAULT 0"
            )
        if not await _column_exists(conn, "app_users", "locked_until"):
            await conn.execute_script(
                "ALTER TABLE app_users ADD COLUMN locked_until DATETIME"
            )
    except Exception:
        # 非 SQLite 方言或表尚未创建：交给后续版本处理，不阻断启动。
        pass
