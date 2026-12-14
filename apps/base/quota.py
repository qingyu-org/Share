import datetime

from fastapi import HTTPException
from tortoise import connections
from tortoise.expressions import Q
from tortoise.functions import Sum

from apps.base.models import FileCodes, StorageReservation
from apps.base.local_share import LOCAL_REF_MARKER
from core.settings import settings
from core.utils import get_now


def owned_storage_queryset(queryset=None):
    """FileCodes that occupy FileCodeBox storage (exclude NAS local-ref rows).

    SQL ``file_path != 'local-ref'`` drops NULLs, so keep null paths explicitly.
    """
    qs = FileCodes.all() if queryset is None else queryset
    return qs.filter(Q(file_path__isnull=True) | ~Q(file_path=LOCAL_REF_MARKER))


def _detect_sql_dialect() -> str:
    """识别当前默认连接的 SQL 方言。

    优先使用 Tortoise capabilities.dialect；
    回退到 db_config 中的 engine 路径字符串。
    """
    conn = connections.get("default")
    dialect = getattr(getattr(conn, "capabilities", None), "dialect", "") or ""
    if dialect:
        return dialect.lower()

    try:
        engine = str(connections.db_config.get("default", {}).get("engine", "")).lower()
    except Exception:
        engine = ""
    if "postgres" in engine or "asyncpg" in engine or "psycopg" in engine:
        return "postgres"
    if "mysql" in engine:
        return "mysql"
    if "sqlite" in engine:
        return "sqlite"
    return "sqlite"


def _sql_placeholders(count: int) -> list[str]:
    """根据数据库方言生成参数占位符（多数据库兼容）。

    SQLite 用 ?，PostgreSQL 用 $1/$2/...，MySQL 用 %s。
    """
    dialect = _detect_sql_dialect()
    if dialect in {"postgres", "postgresql"}:
        return [f"${i}" for i in range(1, count + 1)]
    if dialect == "mysql":
        return ["%s"] * count
    return ["?"] * count


def get_storage_limit() -> int:
    try:
        return max(0, int(getattr(settings, "storage_limit", 0)))
    except (TypeError, ValueError):
        return 0


def _active_reservation_sql(alias: str, now_placeholder: str) -> str:
    """计算容量时仍生效的预留：未过期，或关联的分片/预签名会话尚未清理成功。"""
    return (
        f"({alias}.expires_at > {now_placeholder} OR "
        f"({alias}.token LIKE 'chunk:%' AND EXISTS ("
        f"SELECT 1 FROM uploadchunk uc WHERE uc.upload_id = SUBSTR({alias}.token, 7) "
        f"AND uc.chunk_index = -1)) OR "
        f"({alias}.token LIKE 'presign:%' AND EXISTS ("
        f"SELECT 1 FROM presignuploadsession ps WHERE ps.upload_id = SUBSTR({alias}.token, 9))))"
    )


async def _reserved_storage_total(
    now: datetime.datetime,
    owner_id: int | None = None,
    *,
    exclude_id: int | None = None,
) -> int:
    conn = connections.get("default")
    params: list = []
    placeholders = _sql_placeholders(8)

    def ph(value):
        params.append(value)
        return placeholders[len(params) - 1]

    parts: list[str] = []
    if owner_id is not None:
        parts.append(f"r.owner_id = {ph(owner_id)}")
    if exclude_id is not None:
        parts.append(f"r.id != {ph(exclude_id)}")
    now_expr = ph(now)
    parts.append(_active_reservation_sql("r", now_expr))
    rows = await conn.execute_query_dict(
        f"SELECT COALESCE(SUM(r.size), 0) AS total FROM storagereservation r WHERE {' AND '.join(parts)}",
        params,
    )
    return int(rows[0]["total"] or 0) if rows else 0


def _append_admission_conditions(
    conditions: list[str],
    ph,
    *,
    now: datetime.datetime,
    size: int,
    limit: int,
    owner_id: int | None,
    user_limit: int,
    exclude_id: int | None = None,
) -> None:
    def reservation_where(owner_expr: str | None = None) -> str:
        parts: list[str] = []
        if owner_expr is not None:
            parts.append(f"r.owner_id = {owner_expr}")
        if exclude_id is not None:
            parts.append(f"r.id != {ph(exclude_id)}")
        now_expr = ph(now)
        parts.append(_active_reservation_sql("r", now_expr))
        return " AND ".join(parts)

    if limit:
        reserved_where = reservation_where()
        size_expr = ph(size)
        limit_expr = ph(limit)
        conditions.append(
            f"""(
                COALESCE((SELECT SUM(size) FROM filecodes WHERE file_path IS NULL OR file_path != '{LOCAL_REF_MARKER}'), 0)
                + COALESCE((SELECT SUM(r.size) FROM storagereservation r WHERE {reserved_where}), 0)
                + {size_expr}
            ) <= {limit_expr}"""
        )
    if owner_id is not None and user_limit:
        owner_used = ph(owner_id)
        owner_reserved = ph(owner_id)
        reserved_where = reservation_where(owner_reserved)
        size_expr = ph(size)
        limit_expr = ph(user_limit)
        conditions.append(
            f"""(
                COALESCE((SELECT SUM(size) FROM filecodes WHERE owner_id = {owner_used} AND (file_path IS NULL OR file_path != '{LOCAL_REF_MARKER}')), 0)
                + COALESCE((SELECT SUM(r.size) FROM storagereservation r WHERE {reserved_where}), 0)
                + {size_expr}
            ) <= {limit_expr}"""
        )


async def owner_storage_summary(
    owner_id: int, now: datetime.datetime | None = None
) -> tuple[int, int]:
    """返回 (已持有文件字节数, 仍生效的上传预留字节数)。"""
    used_rows = (
        await owned_storage_queryset(FileCodes.filter(owner_id=owner_id))
        .annotate(total=Sum("size"))
        .values("total")
    )
    used = int(used_rows[0]["total"] or 0) if used_rows else 0
    if now is None:
        now = await get_now()
    reserved = await _reserved_storage_total(now, owner_id=owner_id)
    return used, reserved


def _user_storage_quota_error(limit: int) -> HTTPException:
    return HTTPException(
        status_code=429,
        detail={
            "code": "STORAGE_QUOTA_EXCEEDED",
            "message": (
                f"当前账号的存储空间已达上限（{limit} 字节），"
                "请删除部分文件或联系管理员"
            ),
            "limit": limit,
        },
    )


async def get_storage_usage() -> dict[str, int | None]:
    now = await get_now()
    # SQL 聚合：此函数在每次上传配额检查时调用，禁止全表拉取（D3）
    used_rows = await owned_storage_queryset().annotate(total=Sum("size")).values("total")
    limit = get_storage_limit()
    used_bytes = used_rows[0]["total"] or 0
    reserved_bytes = await _reserved_storage_total(now)
    return {
        "limit": limit,
        "used": used_bytes,
        "reserved": reserved_bytes,
        "available": max(0, limit - used_bytes - reserved_bytes) if limit else None,
    }


async def _claim_owner_on_reservation(
    existing: StorageReservation,
    owner_id: int,
    user_limit: int,
    now: datetime.datetime,
) -> None:
    """Legacy 预留行没有 owner_id：补写前按个人上限做一次原子准入。"""
    conn = connections.get("default")
    if not user_limit:
        await StorageReservation.filter(id=existing.id).update(owner_id=owner_id)
        return
    params: list = []
    placeholders = _sql_placeholders(32)

    def ph(value):
        params.append(value)
        return placeholders[len(params) - 1]

    owner_set = ph(owner_id)
    id_where = ph(existing.id)
    owner_used = ph(owner_id)
    owner_reserved = ph(owner_id)
    exclude_id = ph(existing.id)
    now_expr = ph(now)
    size_expr = ph(existing.size)
    limit_expr = ph(user_limit)
    affected, _ = await conn.execute_query(
        f"""
        UPDATE storagereservation SET owner_id = {owner_set}
        WHERE id = {id_where}
          AND (
            COALESCE((SELECT SUM(size) FROM filecodes WHERE owner_id = {owner_used} AND (file_path IS NULL OR file_path != '{LOCAL_REF_MARKER}')), 0)
            + COALESCE((SELECT SUM(r.size) FROM storagereservation r WHERE r.owner_id = {owner_reserved} AND r.id != {exclude_id} AND {_active_reservation_sql('r', now_expr)}), 0)
            + {size_expr}
          ) <= {limit_expr}
        """,
        params,
    )
    if affected != 1:
        raise _user_storage_quota_error(user_limit)


async def reserve_storage(
    token: str,
    size: int,
    ttl_seconds: int,
    *,
    owner_id: int | None = None,
    user_limit: int = 0,
) -> None:
    requested_size = max(0, int(size))
    limit = get_storage_limit()
    user_limit = max(0, int(user_limit or 0))
    if requested_size == 0:
        return
    if not limit and (owner_id is None or not user_limit):
        return

    now = await get_now()
    expires_at = now + datetime.timedelta(seconds=ttl_seconds)
    conn = connections.get("default")
    existing = await StorageReservation.filter(token=token, expires_at__gt=now).first()
    if existing:
        if existing.size == requested_size:
            if owner_id is not None and existing.owner_id is None:
                await _claim_owner_on_reservation(
                    existing, owner_id, user_limit, now
                )
            return
        raise HTTPException(status_code=409, detail="上传容量预留信息不一致")

    expired = await StorageReservation.filter(token=token, expires_at__lte=now).first()
    if expired:
        if int(expired.size) != requested_size:
            raise HTTPException(status_code=409, detail="上传容量预留信息不一致")
        effective_owner = owner_id if owner_id is not None else expired.owner_id
        effective_user_limit = user_limit if effective_owner is not None else 0
        renew_params: list = []
        placeholders = _sql_placeholders(32)

        def ph_renew(value):
            renew_params.append(value)
            return placeholders[len(renew_params) - 1]

        expires_set = ph_renew(expires_at)
        owner_set = ph_renew(
            owner_id if expired.owner_id is None else expired.owner_id
        )
        id_where = ph_renew(expired.id)
        not_expired = ph_renew(now)
        renew_conditions: list[str] = []
        _append_admission_conditions(
            renew_conditions,
            ph_renew,
            now=now,
            size=requested_size,
            limit=limit,
            owner_id=effective_owner,
            user_limit=effective_user_limit,
            exclude_id=expired.id,
        )
        affected, _ = await conn.execute_query(
            f"""
            UPDATE storagereservation
            SET expires_at = {expires_set}, owner_id = {owner_set}
            WHERE id = {id_where} AND expires_at <= {not_expired}
              AND {' AND '.join(renew_conditions)}
            """,
            renew_params,
        )
        if affected == 1:
            return
        concurrent = await StorageReservation.filter(
            token=token, size=requested_size, expires_at__gt=now
        ).exists()
        if concurrent:
            return
        if effective_owner is not None and effective_user_limit:
            used_rows = (
                await owned_storage_queryset(
                    FileCodes.filter(owner_id=effective_owner)
                )
                .annotate(total=Sum("size"))
                .values("total")
            )
            used = int(used_rows[0]["total"] or 0) if used_rows else 0
            reserved_other = await _reserved_storage_total(
                now, effective_owner, exclude_id=expired.id
            )
            if used + reserved_other + requested_size > effective_user_limit:
                raise _user_storage_quota_error(effective_user_limit)
        raise HTTPException(status_code=507, detail="存储空间已达到管理员设置的容量上限")

    try:
        params: list = []
        placeholders = _sql_placeholders(32)

        def ph(value):
            params.append(value)
            return placeholders[len(params) - 1]

        select_ph = [ph(token), ph(requested_size), ph(expires_at), ph(owner_id)]
        conditions: list[str] = []
        _append_admission_conditions(
            conditions,
            ph,
            now=now,
            size=requested_size,
            limit=limit,
            owner_id=owner_id,
            user_limit=user_limit,
        )
        affected, _ = await conn.execute_query(
            f"""
            INSERT INTO storagereservation (token, size, expires_at, owner_id)
            SELECT {', '.join(select_ph)}
            WHERE {' AND '.join(conditions)}
            """,
            params,
        )
    except Exception:
        concurrent = await StorageReservation.filter(
            token=token, size=requested_size, expires_at__gt=now
        ).exists()
        if concurrent:
            return
        raise
    if affected != 1:
        concurrent = await StorageReservation.filter(
            token=token, size=requested_size, expires_at__gt=now
        ).exists()
        if concurrent:
            return
        if owner_id is not None and user_limit:
            used, reserved = await owner_storage_summary(owner_id, now)
            if used + reserved + requested_size > user_limit:
                raise _user_storage_quota_error(user_limit)
        raise HTTPException(status_code=507, detail="存储空间已达到管理员设置的容量上限")


async def release_storage(token: str) -> None:
    await StorageReservation.filter(token=token).delete()
