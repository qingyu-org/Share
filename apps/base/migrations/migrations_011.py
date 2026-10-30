"""单用户累计限制：累计下载流量与当前存储占用上限。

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
        if not await _column_exists(conn, "app_users", "download_bytes_limit"):
            await conn.execute_script(
                "ALTER TABLE app_users ADD COLUMN download_bytes_limit BIGINT"
            )
        if not await _column_exists(conn, "app_users", "storage_bytes_limit"):
            await conn.execute_script(
                "ALTER TABLE app_users ADD COLUMN storage_bytes_limit BIGINT"
            )
    except Exception:
        # 非 SQLite 方言或表尚未创建：交给后续版本处理，不阻断启动。
        pass
