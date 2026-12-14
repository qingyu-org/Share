"""上传容量预留增加 owner_id，用于并发场景下按用户执行存储上限准入。

存量预留行的 owner_id 为 NULL，仍计入站点总容量；新代码在用户上传时会写入
owner_id，并在同一条原子 INSERT ... SELECT 中同时校验站点总容量与个人上限。
"""

from tortoise import connections


async def _column_exists(conn, table: str, column: str) -> bool:
    rows = await conn.execute_query_dict(f"PRAGMA table_info({table})")
    return any(str(row.get("name")) == column for row in rows)


async def migrate():
    conn = connections.get("default")
    try:
        if not await _column_exists(conn, "storagereservation", "owner_id"):
            await conn.execute_script(
                "ALTER TABLE storagereservation ADD COLUMN owner_id INTEGER"
            )
        await conn.execute_script(
            "CREATE INDEX IF NOT EXISTS idx_storagereservation_owner_id "
            "ON storagereservation (owner_id)"
        )
    except Exception:
        # 非 SQLite 方言或表尚未创建：交给后续版本处理，不阻断启动。
        pass
