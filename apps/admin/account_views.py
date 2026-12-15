"""管理后台：用户管理、审计日志、认证设置、OAuth 服务商与 IP 库。"""
from __future__ import annotations

import datetime
import re
from typing import Any, Optional

from fastapi import APIRouter, Depends, HTTPException, Query, Request, Response
from pydantic import BaseModel
from tortoise.expressions import Q
from tortoise.functions import Count, Sum

from apps.admin.config_service import keyvalue_write_lock
from apps.admin.dependencies import admin_required
from apps.base.accounts import (
    ROLE_ADMIN,
    ROLE_USER,
    STATUS_ACTIVE,
    STATUS_DISABLED,
    change_admin_username as change_username,
    serialize_provider,
    serialize_user,
    set_session_cookie,
    validate_password,
    validate_username,
    write_log,
)
from apps.base.config import refresh_settings
from apps.base.ip_region import download_xdb, status as ip2region_status
from apps.base.mailer import is_valid_email, normalize_email, send_email, smtp_configured
from apps.base.models import AccessLog, DailyUsage, FileCodes, KeyValue, OAuthAccount, OAuthProvider, User
from apps.base.quota import owned_storage_queryset
from core.response import APIResponse
from core.security import normalize_public_url
from core.settings import AUTH_POLICY_SAVED_KEY, settings
from core.utils import get_now, hash_password

admin_account_api = APIRouter(
    prefix="/admin", tags=["管理-账户"], dependencies=[Depends(admin_required)]
)

PROVIDER_SLUG_RE = re.compile(r"^[a-z0-9][a-z0-9_-]{1,31}$")
AUTH_SETTING_KEYS = {
    "name",
    "description",
    "site_icon",
    "public_url",
    "page_explain",
    "upload_size",
    "max_chunk_count",
    "max_chunk_size",
    "max_concurrent_chunk_uploads",
    "mcp_max_body_size",
    "storage_limit",
    "allowed_file_types",
    "expire_style",
    "enable_chunk",
    "register_enabled",
    "password_login_enabled",
    "email_login_enabled",
    "email_code_login_enabled",
    "email_register_verify",
    "oauth_login_enabled",
    "oauth_register_enabled",
    "oauth_auto_link_email",
    "download_require_login",
    "open_upload",
    "user_session_expire_days",
    "password_min_length",
    "default_user_valid_days",
    "self_renew_enabled",
    "renew_days",
    "max_user_valid_days",
    "default_daily_upload_bytes",
    "default_daily_download_bytes",
    "default_daily_upload_count",
    "default_daily_download_count",
    "default_download_bytes_limit",
    "default_storage_bytes_limit",
    "max_expire_count",
    "upload_size",
    "storage_limit",
    "enable_chunk",
    "log_retention_days",
    "smtp_enabled",
    "smtp_host",
    "smtp_port",
    "smtp_username",
    "smtp_password",
    "smtp_from",
    "smtp_from_name",
    "smtp_use_tls",
    "smtp_use_ssl",
    "email_code_ttl_seconds",
    "email_code_cooldown_seconds",
    "email_code_daily_limit",
    "ip2region_enabled",
    "ip2region_auto_download",
    "ip2region_xdb_path",
    "ip2region_download_url",
}

INT_SETTING_KEYS = {
    "register_enabled",
    "password_login_enabled",
    "email_login_enabled",
    "email_code_login_enabled",
    "email_register_verify",
    "oauth_login_enabled",
    "oauth_register_enabled",
    "oauth_auto_link_email",
    "download_require_login",
    "open_upload",
    "user_session_expire_days",
    "password_min_length",
    "default_user_valid_days",
    "self_renew_enabled",
    "renew_days",
    "max_user_valid_days",
    "default_daily_upload_bytes",
    "default_daily_download_bytes",
    "default_daily_upload_count",
    "default_daily_download_count",
    "default_download_bytes_limit",
    "default_storage_bytes_limit",
    "max_expire_count",
    "upload_size",
    "max_chunk_count",
    "max_chunk_size",
    "max_concurrent_chunk_uploads",
    "mcp_max_body_size",
    "storage_limit",
    "enable_chunk",
    "log_retention_days",
    "smtp_enabled",
    "smtp_port",
    "smtp_use_tls",
    "smtp_use_ssl",
    "email_code_ttl_seconds",
    "email_code_cooldown_seconds",
    "email_code_daily_limit",
    "ip2region_enabled",
    "ip2region_auto_download",
}

STRING_SETTING_KEYS = AUTH_SETTING_KEYS - INT_SETTING_KEYS


def _bool(value) -> bool:
    if isinstance(value, str):
        return value.strip().lower() in {"1", "true", "on", "yes"}
    return bool(value)


def _int_value(value, default: int = 0) -> int:
    try:
        return int(value)
    except (TypeError, ValueError):
        return default


def _aware(value):
    if value is None:
        return None
    if value.tzinfo is None:
        return value.replace(tzinfo=datetime.timezone(datetime.timedelta(hours=8)))
    return value


class AdminUserCreate(BaseModel):
    username: str
    email: str = ""
    password: str
    role: str = ROLE_USER
    expire_days: Optional[int] = None
    remark: str = ""
    daily_upload_bytes: Optional[int] = None
    daily_download_bytes: Optional[int] = None
    daily_upload_count: Optional[int] = None
    daily_download_count: Optional[int] = None
    download_bytes_limit: Optional[int] = None
    storage_bytes_limit: Optional[int] = None


class AdminUserUpdate(BaseModel):
    username: Optional[str] = None
    email: Optional[str] = None
    status: Optional[str] = None
    role: Optional[str] = None
    expire_at: Optional[str] = None
    extend_days: Optional[int] = None
    remark: Optional[str] = None
    must_change_password: Optional[bool] = None
    daily_upload_bytes: Optional[int] = None
    daily_download_bytes: Optional[int] = None
    daily_upload_count: Optional[int] = None
    daily_download_count: Optional[int] = None
    download_bytes_limit: Optional[int] = None
    storage_bytes_limit: Optional[int] = None


class ResetPasswordRequest(BaseModel):
    password: str
    force_change: bool = True


class RenewRequest(BaseModel):
    days: int = 30


class AuthSettingsUpdate(BaseModel):
    values: dict[str, Any]


class AdminUsernameRequest(BaseModel):
    current_password: str
    username: str


class ProviderData(BaseModel):
    slug: str
    name: str
    enabled: bool = False
    client_id: str = ""
    client_secret: str = ""
    auth_url: str = ""
    token_url: str = ""
    userinfo_url: str = ""
    scopes: str = "openid profile email"
    id_field: str = "sub"
    email_field: str = "email"
    name_field: str = "name"


class SmtpTestRequest(BaseModel):
    email: str


def _page(page: int, size: int) -> tuple[int, int]:
    return max(1, page), min(max(1, size), 100)


def _user_item(user: User) -> dict[str, Any]:
    data = serialize_user(user, include_admin_fields=True)
    data["quota_overrides"] = data.pop("quota_overrides", {})
    return data


async def _actor_for_log(request: Request) -> dict[str, Any]:
    """审计日志的操作者：环境管理员用配置的账号名，数据库管理员带 user_id。"""
    from apps.base.accounts import resolve_actor

    actor = await resolve_actor(request)
    if not actor:
        return {"username": "admin"}
    return {
        "username": actor.get("username") or "admin",
        "user_id": actor.get("user_id"),
    }


def _parse_datetime(value: str | None) -> Optional[datetime.datetime]:
    if value is None:
        return None
    value = str(value).strip()
    if not value:
        return None
    try:
        parsed = datetime.datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError:
        raise HTTPException(400, "到期时间格式不正确，请使用 ISO 8601")
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=datetime.timezone(datetime.timedelta(hours=8)))
    return parsed


def _parse_day(value: str | None) -> Optional[datetime.date]:
    if not value:
        return None
    try:
        return datetime.date.fromisoformat(value)
    except ValueError:
        raise HTTPException(400, "日期格式不正确，应为 YYYY-MM-DD")


def _apply_quota(value: Optional[int], label: str) -> Optional[int]:
    if value is None:
        return None
    try:
        parsed = int(value)
    except (TypeError, ValueError):
        raise HTTPException(400, f"{label}格式不正确")
    if parsed < 0:
        raise HTTPException(400, f"{label}不能小于 0")
    return parsed


# ============================================================================
# 概览
# ============================================================================


@admin_account_api.get("/console/overview")
async def console_overview():
    now = await get_now()
    start = now.replace(hour=0, minute=0, second=0, microsecond=0)

    users_total = await User.all().count()
    users_active = await User.filter(status=STATUS_ACTIVE).count()
    users_disabled = await User.filter(status=STATUS_DISABLED).count()
    users_expired = await User.filter(expire_at__lte=now).count()

    files_total = await FileCodes.all().count()
    storage_used = (
        await owned_storage_queryset().annotate(total=Sum("size")).values("total")
    )[0]["total"] or 0
    uploads_today = await AccessLog.filter(kind="upload", created_at__gte=start).count()
    downloads_today = await AccessLog.filter(
        kind="download", created_at__gte=start
    ).count()
    guest_uploads_today = await AccessLog.filter(
        kind="upload", created_at__gte=start, user_id__isnull=True
    ).count()
    guest_downloads_today = await AccessLog.filter(
        kind="download", created_at__gte=start, user_id__isnull=True
    ).count()
    upload_bytes_today = (
        await AccessLog.filter(kind="upload", created_at__gte=start)
        .annotate(total=Sum("file_size"))
        .values("total")
    )[0]["total"] or 0
    download_bytes_today = (
        await AccessLog.filter(kind="download", created_at__gte=start)
        .annotate(total=Sum("file_size"))
        .values("total")
    )[0]["total"] or 0

    recent_logs = await AccessLog.all().order_by("-created_at").limit(10)
    top_regions_rows = await (
        AccessLog.filter(created_at__gte=start, region__isnull=False)
        .exclude(region="")
        .annotate(count=Count("id"))
        .values("region", "count")
    )
    top_regions_rows = [
        row
        for row in top_regions_rows
        if row.get("region") and (row.get("count") or 0) > 0
    ]
    top_regions_rows = sorted(
        top_regions_rows, key=lambda row: row.get("count") or 0, reverse=True
    )[:8]

    return APIResponse(
        detail={
            "users": {
                "total": users_total,
                "active": users_active,
                "disabled": users_disabled,
                "expired": users_expired,
            },
            "files": {
                "total": files_total,
                "storage_used": storage_used,
                "storage_limit": _int_value(getattr(settings, "storage_limit", 0)),
                "storage_backend": getattr(settings, "file_storage", "local"),
            },
            "today": {
                "uploads": uploads_today,
                "downloads": downloads_today,
                "guest_uploads": guest_uploads_today,
                "guest_downloads": guest_downloads_today,
                "upload_bytes": upload_bytes_today,
                "download_bytes": download_bytes_today,
            },
            "recent_logs": [_log_item(row) for row in recent_logs],
            "top_regions": [
                {"region": row["region"], "count": row["count"]}
                for row in top_regions_rows
            ],
            "ip2region": ip2region_status(),
            "auth": {
                "register_enabled": _bool(getattr(settings, "register_enabled", 0)),
                "open_upload": _bool(getattr(settings, "open_upload", 1)),
                "download_require_login": _bool(
                    getattr(settings, "download_require_login", 0)
                ),
                "oauth_login_enabled": _bool(
                    getattr(settings, "oauth_login_enabled", 0)
                ),
                "smtp_configured": smtp_configured(),
            },
        }
    )


# ============================================================================
# 用户管理
# ============================================================================


@admin_account_api.get("/users")
async def admin_list_users(
    page: int = Query(1),
    size: int = Query(20),
    keyword: str = "",
    status: str = "",
    role: str = "",
):
    page, size = _page(page, size)
    query = User.all()
    keyword = keyword.strip()
    if keyword:
        query = query.filter(
            Q(username__icontains=keyword) | Q(email__icontains=keyword)
        )
    if status in {STATUS_ACTIVE, STATUS_DISABLED}:
        query = query.filter(status=status)
    if role in {ROLE_USER, ROLE_ADMIN}:
        query = query.filter(role=role)
    total = await query.count()
    rows = await query.order_by("-created_at").offset((page - 1) * size).limit(size)
    data = []
    now = await get_now()
    for user in rows:
        usage = await DailyUsage.filter(user_id=user.id, day=now.date()).first()
        item = _user_item(user)
        item["today"] = {
            "upload_bytes": usage.upload_bytes if usage else 0,
            "download_bytes": usage.download_bytes if usage else 0,
            "upload_count": usage.upload_count if usage else 0,
            "download_count": usage.download_count if usage else 0,
        }
        item["file_count"] = await FileCodes.filter(owner_id=user.id).count()
        data.append(item)
    return APIResponse(
        detail={"page": page, "size": size, "total": total, "data": data}
    )


@admin_account_api.post("/users")
async def admin_create_user(data: AdminUserCreate, request: Request):
    username = validate_username(data.username)
    password = validate_password(data.password)
    email = normalize_email(data.email)
    if email and not is_valid_email(email):
        raise HTTPException(400, "邮箱格式不正确")
    if await User.filter(username=username).exists():
        raise HTTPException(409, "用户名已存在")
    if email and await User.filter(email=email).exists():
        raise HTTPException(409, "邮箱已被使用")
    role = data.role if data.role in {ROLE_USER, ROLE_ADMIN} else ROLE_USER
    now = await get_now()
    expire_days = data.expire_days
    if expire_days is None:
        expire_days = _int_value(getattr(settings, "default_user_valid_days", 30))
    expire_days = max(0, int(expire_days))
    user = await User.create(
        username=username,
        email=email or None,
        password_hash=hash_password(password),
        role=role,
        status=STATUS_ACTIVE,
        expire_at=(now + datetime.timedelta(days=expire_days))
        if expire_days > 0
        else None,
        remark=(data.remark or "")[:500] or None,
        daily_upload_bytes=_apply_quota(data.daily_upload_bytes, "每日上传流量"),
        daily_download_bytes=_apply_quota(data.daily_download_bytes, "每日下载流量"),
        daily_upload_count=_apply_quota(data.daily_upload_count, "每日上传次数"),
        daily_download_count=_apply_quota(data.daily_download_count, "每日下载次数"),
        download_bytes_limit=_apply_quota(
            data.download_bytes_limit, "累计下载流量"
        ),
        storage_bytes_limit=_apply_quota(
            data.storage_bytes_limit, "存储空间"
        ),
    )
    await write_log(
        "admin_user_create",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"创建用户 {user.username} (id={user.id})",
    )
    return APIResponse(detail={"user": _user_item(user)})


@admin_account_api.get("/users/{user_id}")
async def admin_get_user(user_id: int):
    user = await User.filter(id=user_id).first()
    if not user:
        raise HTTPException(404, "用户不存在")
    now = await get_now()
    usage = await DailyUsage.filter(user_id=user_id, day=now.date()).first()
    item = _user_item(user)
    item["today"] = {
        "upload_bytes": usage.upload_bytes if usage else 0,
        "download_bytes": usage.download_bytes if usage else 0,
        "upload_count": usage.upload_count if usage else 0,
        "download_count": usage.download_count if usage else 0,
    }
    item["file_count"] = await FileCodes.filter(owner_id=user_id).count()
    return APIResponse(detail={"user": item})


@admin_account_api.patch("/users/{user_id}")
async def admin_update_user(
    user_id: int, data: AdminUserUpdate, request: Request
):
    user = await User.filter(id=user_id).first()
    if not user:
        raise HTTPException(404, "用户不存在")
    fields = data.model_fields_set
    update: dict[str, Any] = {}

    if "username" in fields:
        username = validate_username(data.username or "")
        if username != user.username:
            if await User.filter(username__iexact=username).exclude(
                id=user_id
            ).exists():
                raise HTTPException(409, "用户名已被占用")
            update["username"] = username
    if "email" in fields:
        email = normalize_email(data.email or "")
        if email and not is_valid_email(email):
            raise HTTPException(400, "邮箱格式不正确")
        if email and await User.filter(email=email).exclude(id=user_id).exists():
            raise HTTPException(409, "邮箱已被其他用户使用")
        update["email"] = email or None
    if "status" in fields:
        if data.status not in {STATUS_ACTIVE, STATUS_DISABLED}:
            raise HTTPException(400, "状态不正确")
        update["status"] = data.status
    if "role" in fields:
        if data.role not in {ROLE_USER, ROLE_ADMIN}:
            raise HTTPException(400, "角色不正确")
        update["role"] = data.role
    if "remark" in fields:
        update["remark"] = (data.remark or "")[:500] or None
    if "must_change_password" in fields:
        update["must_change_password"] = bool(data.must_change_password)
    if "expire_at" in fields:
        update["expire_at"] = _parse_datetime(data.expire_at)
    if "extend_days" in fields and data.extend_days is not None:
        days = int(data.extend_days)
        if days <= 0:
            raise HTTPException(400, "续期天数必须大于 0")
        now = await get_now()
        current_expire = _aware(user.expire_at)
        base = current_expire if current_expire and current_expire > now else now
        update["expire_at"] = base + datetime.timedelta(days=days)
    for key, label in (
        ("daily_upload_bytes", "每日上传流量"),
        ("daily_download_bytes", "每日下载流量"),
        ("daily_upload_count", "每日上传次数"),
        ("daily_download_count", "每日下载次数"),
        ("download_bytes_limit", "累计下载流量"),
        ("storage_bytes_limit", "存储空间"),
    ):
        if key in fields:
            update[key] = _apply_quota(getattr(data, key), label)

    # 禁用/改角色时强制旧会话失效，避免权限变更后仍可继续使用。
    if update.get("status") == STATUS_DISABLED or (
        "role" in update and update["role"] != user.role
    ):
        update["token_version"] = (user.token_version or 0) + 1

    if update:
        await User.filter(id=user_id).update(**update)
        user = await User.get(id=user_id)
    await write_log(
        "admin_user_update",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"更新用户 {user.username}: {sorted(update.keys())}",
    )
    return APIResponse(detail={"user": _user_item(user)})


@admin_account_api.delete("/users/{user_id}")
async def admin_delete_user(user_id: int, request: Request):
    user = await User.filter(id=user_id).first()
    if not user:
        raise HTTPException(404, "用户不存在")
    username = user.username
    # 分享保留但转为游客归属，避免删除用户误删文件；日志保留用于溯源。
    await FileCodes.filter(owner_id=user_id).update(owner_id=None)
    await OAuthAccount.filter(user_id=user_id).delete()
    await DailyUsage.filter(user_id=user_id).delete()
    await User.filter(id=user_id).delete()
    await write_log(
        "admin_user_delete",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"删除用户 {username} (id={user_id})",
    )
    return APIResponse(detail={"ok": True})


@admin_account_api.post("/users/{user_id}/reset-password")
async def admin_reset_password(
    user_id: int, data: ResetPasswordRequest, request: Request
):
    user = await User.filter(id=user_id).first()
    if not user:
        raise HTTPException(404, "用户不存在")
    password = validate_password(data.password)
    await User.filter(id=user_id).update(
        password_hash=hash_password(password),
        must_change_password=bool(data.force_change),
        token_version=(user.token_version or 0) + 1,
        # 管理员重置密码后解除连续失败锁定。
        failed_login_count=0,
        locked_until=None,
    )
    await write_log(
        "admin_password_reset",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"重置用户 {user.username} 的密码",
    )
    return APIResponse(detail={"ok": True})


@admin_account_api.post("/users/{user_id}/unlock")
async def admin_unlock_user(user_id: int, request: Request):
    user = await User.filter(id=user_id).first()
    if not user:
        raise HTTPException(404, "用户不存在")
    await User.filter(id=user_id).update(failed_login_count=0, locked_until=None)
    await write_log(
        "admin_user_unlock",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"解除用户 {user.username} 的登录锁定",
    )
    return APIResponse(detail={"ok": True})


@admin_account_api.post("/users/{user_id}/renew")
async def admin_renew_user(user_id: int, data: RenewRequest, request: Request):
    user = await User.filter(id=user_id).first()
    if not user:
        raise HTTPException(404, "用户不存在")
    days = int(data.days)
    if days <= 0:
        raise HTTPException(400, "续期天数必须大于 0")
    now = await get_now()
    current_expire = _aware(user.expire_at)
    base = current_expire if current_expire and current_expire > now else now
    new_expire = base + datetime.timedelta(days=days)
    await User.filter(id=user_id).update(expire_at=new_expire)
    await write_log(
        "admin_user_renew",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"用户 {user.username} 续期至 {new_expire.isoformat()}",
    )
    return APIResponse(detail={"expire_at": new_expire, "days_added": days})


@admin_account_api.post("/users/{user_id}/logout")
async def admin_force_logout(user_id: int, request: Request):
    user = await User.filter(id=user_id).first()
    if not user:
        raise HTTPException(404, "用户不存在")
    await User.filter(id=user_id).update(token_version=(user.token_version or 0) + 1)
    await write_log(
        "admin_user_logout",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"强制用户 {user.username} 下线",
    )
    return APIResponse(detail={"ok": True})


# ============================================================================
# 审计日志
# ============================================================================


def _log_item(row: AccessLog) -> dict[str, Any]:
    return {
        "id": row.id,
        "kind": row.kind,
        "user_id": row.user_id,
        "username": row.username,
        "file_code": row.file_code,
        "file_name": row.file_name,
        "file_size": row.file_size,
        "file_type": row.file_type,
        "ip": row.ip,
        "region": row.region,
        "user_agent": row.user_agent,
        "status": row.status,
        "detail": row.detail,
        "created_at": row.created_at,
    }


@admin_account_api.get("/logs")
async def admin_logs(
    page: int = Query(1),
    size: int = Query(20),
    kind: str = "",
    user_id: str = "",
    keyword: str = "",
    ip: str = "",
    region: str = "",
    date_from: str = "",
    date_to: str = "",
):
    page, size = _page(page, size)
    query = AccessLog.all()
    if kind == "admin":
        # 管理操作统一以 admin_ 前缀记录，日志页用「管理操作」一次筛出。
        query = query.filter(kind__startswith="admin_")
    elif kind:
        query = query.filter(kind=kind)
    if user_id:
        try:
            query = query.filter(user_id=int(user_id))
        except ValueError:
            raise HTTPException(400, "user_id 必须是整数")
    if keyword.strip():
        value = keyword.strip()
        query = query.filter(
            Q(username__icontains=value)
            | Q(file_name__icontains=value)
            | Q(file_code__icontains=value)
            | Q(detail__icontains=value)
        )
    if ip.strip():
        query = query.filter(ip__icontains=ip.strip())
    if region.strip():
        query = query.filter(region__icontains=region.strip())
    start_day = _parse_day(date_from)
    end_day = _parse_day(date_to)
    if start_day:
        query = query.filter(
            created_at__gte=datetime.datetime.combine(
                start_day,
                datetime.time.min,
                tzinfo=datetime.timezone(datetime.timedelta(hours=8)),
            )
        )
    if end_day:
        query = query.filter(
            created_at__lte=datetime.datetime.combine(
                end_day,
                datetime.time.max,
                tzinfo=datetime.timezone(datetime.timedelta(hours=8)),
            )
        )
    total = await query.count()
    rows = await query.order_by("-created_at").offset((page - 1) * size).limit(size)
    return APIResponse(
        detail={
            "page": page,
            "size": size,
            "total": total,
            "data": [_log_item(row) for row in rows],
        }
    )


# ============================================================================
# 认证设置
# ============================================================================


async def _oauth_ready() -> bool:
    return bool(await OAuthProvider.filter(enabled=True).exists())


@admin_account_api.get("/auth-settings")
async def get_auth_settings():
    values = {key: getattr(settings, key, None) for key in AUTH_SETTING_KEYS}
    if values.get("smtp_password"):
        values["smtp_password"] = "••••••••"
    return APIResponse(
        detail={
            "values": values,
            "smtp_configured": smtp_configured(),
            "oauth_ready": await _oauth_ready(),
            "oauth_callback_url": "/auth/oauth/callback",
        }
    )


def _coerce_auth_settings(values: dict[str, Any]) -> dict[str, Any]:
    next_values: dict[str, Any] = {}
    for key, value in values.items():
        if key not in AUTH_SETTING_KEYS:
            continue
        if key in {"allowed_file_types", "expire_style"}:
            if isinstance(value, str):
                items = [item.strip() for item in value.split(",") if item.strip()]
            elif isinstance(value, list):
                items = [str(item).strip() for item in value if str(item).strip()]
            else:
                items = []
            next_values[key] = items
            continue
        if key in INT_SETTING_KEYS:
            if value == "" or value is None:
                continue
            try:
                next_values[key] = int(value)
            except (TypeError, ValueError):
                raise HTTPException(400, f"{key} 必须是整数")
        else:
            next_values[key] = str(value or "")

    if "public_url" in next_values:
        try:
            next_values["public_url"] = normalize_public_url(next_values["public_url"])
        except ValueError as exc:
            raise HTTPException(400, str(exc))
    if "expire_style" in next_values:
        if not next_values["expire_style"]:
            raise HTTPException(400, "至少需要保留一种过期方式")
        invalid = set(next_values["expire_style"]) - {
            "day",
            "hour",
            "minute",
            "forever",
            "count",
        }
        if invalid:
            raise HTTPException(400, "存在无效的过期方式")
    if "allowed_file_types" in next_values and not next_values["allowed_file_types"]:
        next_values["allowed_file_types"] = ["*"]
    if "upload_size" in next_values and next_values["upload_size"] < 1:
        raise HTTPException(400, "单文件大小上限必须大于 0")

    checks = {
        "password_min_length": (6, 64),
        "user_session_expire_days": (1, 365),
        "default_user_valid_days": (0, 3650),
        "renew_days": (1, 3650),
        "max_user_valid_days": (0, 3650),
        "log_retention_days": (1, 365),
        "smtp_port": (1, 65535),
        "email_code_ttl_seconds": (60, 3600),
        "email_code_cooldown_seconds": (0, 3600),
        "email_code_daily_limit": (1, 1000),
        "max_expire_count": (1, 100000),
        "max_chunk_count": (0, 100000),
        "max_chunk_size": (0, 1024 * 1024 * 1024),
        "max_concurrent_chunk_uploads": (0, 256),
        "mcp_max_body_size": (0, 64 * 1024 * 1024),
    }
    for key, (low, high) in checks.items():
        if key in next_values and not low <= next_values[key] <= high:
            raise HTTPException(400, f"{key} 必须在 {low}-{high} 之间")
    for key in (
        "default_daily_upload_bytes",
        "default_daily_download_bytes",
        "default_daily_upload_count",
        "default_daily_download_count",
        "default_download_bytes_limit",
        "default_storage_bytes_limit",
    ):
        if key in next_values and next_values[key] < 0:
            raise HTTPException(400, f"{key} 不能小于 0")

    merged = {
        key: getattr(settings, key, None) for key in AUTH_SETTING_KEYS
    }
    merged.update(next_values)
    if int(merged.get("smtp_enabled") or 0):
        if not str(merged.get("smtp_host") or "").strip():
            raise HTTPException(400, "启用 SMTP 时必须填写 SMTP 主机")
        if not str(merged.get("smtp_from") or "").strip():
            raise HTTPException(400, "启用 SMTP 时必须填写发件地址")
        if int(merged.get("smtp_use_tls") or 0) and int(
            merged.get("smtp_use_ssl") or 0
        ):
            raise HTTPException(400, "STARTTLS 与 SSL 直连只能选择一种")
    return next_values


async def _validate_auth_combination(next_values: dict[str, Any]) -> None:
    merged = {key: getattr(settings, key, None) for key in AUTH_SETTING_KEYS}
    merged.update(next_values)
    smtp_ready = bool(
        int(merged.get("smtp_enabled") or 0)
        and str(merged.get("smtp_host") or "").strip()
        and str(merged.get("smtp_from") or "").strip()
    )
    if int(merged.get("email_code_login_enabled") or 0) and not smtp_ready:
        raise HTTPException(
            400,
            "开启邮箱验证码登录前必须先启用并完整配置 SMTP",
        )
    if int(merged.get("register_enabled") or 0):
        email_ready = smtp_ready and bool(
            int(merged.get("email_register_verify") or 0)
        )
        oauth_ready = bool(
            int(merged.get("oauth_register_enabled") or 0)
            and await _oauth_ready()
        )
        if not email_ready and not oauth_ready:
            raise HTTPException(
                400,
                "开启注册前必须至少配置一种有效认证："
                "启用 SMTP 并开启邮箱验证码，或启用 OAuth 注册并至少启用一个服务商",
            )

    # 环境管理员始终可用密码登录作为恢复入口；这里防止普通用户被配置成
    # “所有登录方式都不可用”而只能看到登录页。
    password_login = bool(int(merged.get("password_login_enabled") or 0))
    email_code_login = bool(int(merged.get("email_code_login_enabled") or 0)) and smtp_ready
    oauth_login = bool(int(merged.get("oauth_login_enabled") or 0)) and await _oauth_ready()
    if not (password_login or email_code_login or oauth_login):
        raise HTTPException(
            400,
            "至少保留一种可用的普通用户登录方式：密码登录、已配置 SMTP 的邮箱验证码登录，"
            "或已启用服务商的 OAuth 登录",
        )


@admin_account_api.patch("/auth-settings")
async def update_auth_settings(data: AuthSettingsUpdate, request: Request):
    next_values = _coerce_auth_settings(data.values)
    await _validate_auth_combination(next_values)

    async with keyvalue_write_lock:
        record = await KeyValue.filter(key="settings").first()
        if not record:
            raise HTTPException(500, "系统配置不存在")
        stored = dict(record.value or {})
        for key, value in next_values.items():
            if key == "smtp_password" and value in {"", "••••••••"}:
                continue
            stored[key] = value
        # 管理端显式保存认证设置后，总注册开关成为所有 OAuth 新建账号入口
        # （含登录入口的自动注册）的权威策略；升级前的旧配置没有该标记。
        stored[AUTH_POLICY_SAVED_KEY] = 1
        record.value = stored
        await record.save()
    await refresh_settings(force=True)
    await write_log(
        "admin_auth_settings",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"更新认证设置: {sorted(next_values.keys())}",
    )
    return APIResponse(detail={"ok": True})


@admin_account_api.post("/smtp/test")
async def smtp_test(data: SmtpTestRequest):
    if not smtp_configured():
        raise HTTPException(400, "请先启用并配置 SMTP")
    email = normalize_email(data.email)
    if not is_valid_email(email):
        raise HTTPException(400, "邮箱格式不正确")
    try:
        await send_email(
            email,
            f"【{settings.name}】SMTP 测试邮件",
            "这是一封来自 FileCodeBox 的 SMTP 测试邮件，收到即表示配置成功。",
        )
    except Exception as exc:
        raise HTTPException(502, f"发送失败：{exc}")
    return APIResponse(detail={"ok": True})


# ============================================================================
# OAuth 服务商
# ============================================================================


def _validate_provider_data(data: ProviderData) -> None:
    if not PROVIDER_SLUG_RE.match(data.slug or ""):
        raise HTTPException(400, "服务商标识仅允许小写字母、数字、下划线和连字符（2-32 位）")
    if not (data.name or "").strip():
        raise HTTPException(400, "服务商名称不能为空")
    for label, value in (
        ("授权地址", data.auth_url),
        ("令牌地址", data.token_url),
        ("用户信息地址", data.userinfo_url),
    ):
        value = str(value or "").strip()
        if not value:
            raise HTTPException(400, f"{label}不能为空")
        from urllib.parse import urlsplit

        parsed = urlsplit(value)
        if parsed.scheme not in {"http", "https"} or not parsed.netloc:
            raise HTTPException(400, f"{label}必须是 http(s) 完整 URL")
    if data.enabled and (not data.client_id or not data.client_secret):
        raise HTTPException(400, "启用服务商前必须填写 Client ID 和 Client Secret")


@admin_account_api.get("/oauth-providers")
async def list_oauth_providers():
    rows = await OAuthProvider.all().order_by("id")
    return APIResponse(
        detail={"data": [serialize_provider(row) for row in rows]}
    )


@admin_account_api.post("/oauth-providers")
async def create_oauth_provider(data: ProviderData, request: Request):
    _validate_provider_data(data)
    if await OAuthProvider.filter(slug=data.slug).exists():
        raise HTTPException(409, "服务商标识已存在")
    provider = await OAuthProvider.create(
        slug=data.slug,
        name=data.name.strip(),
        enabled=data.enabled,
        client_id=data.client_id,
        client_secret=data.client_secret,
        auth_url=data.auth_url,
        token_url=data.token_url,
        userinfo_url=data.userinfo_url,
        scopes=data.scopes or "openid profile email",
        id_field=data.id_field or "sub",
        email_field=data.email_field or "email",
        name_field=data.name_field or "name",
    )
    await write_log(
        "admin_oauth_provider",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"新增 OAuth 服务商 {provider.slug}",
    )
    return APIResponse(detail={"provider": serialize_provider(provider)})


@admin_account_api.patch("/oauth-providers/{provider_id}")
async def update_oauth_provider(
    provider_id: int, data: ProviderData, request: Request
):
    provider = await OAuthProvider.filter(id=provider_id).first()
    if not provider:
        raise HTTPException(404, "服务商不存在")
    secret = data.client_secret
    if secret in {"", "••••••••"}:
        secret = provider.client_secret
    # 编辑时允许留空密钥沿用旧值，因此先补齐再走统一的必填校验。
    data.client_secret = secret
    _validate_provider_data(data)
    if await OAuthProvider.filter(slug=data.slug).exclude(id=provider_id).exists():
        raise HTTPException(409, "服务商标识已存在")
    await OAuthProvider.filter(id=provider_id).update(
        slug=data.slug,
        name=data.name.strip(),
        enabled=data.enabled,
        client_id=data.client_id,
        client_secret=secret,
        auth_url=data.auth_url,
        token_url=data.token_url,
        userinfo_url=data.userinfo_url,
        scopes=data.scopes or "openid profile email",
        id_field=data.id_field or "sub",
        email_field=data.email_field or "email",
        name_field=data.name_field or "name",
    )
    provider = await OAuthProvider.get(id=provider_id)
    await write_log(
        "admin_oauth_provider",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"更新 OAuth 服务商 {provider.slug}",
    )
    return APIResponse(detail={"provider": serialize_provider(provider)})


@admin_account_api.delete("/oauth-providers/{provider_id}")
async def delete_oauth_provider(provider_id: int, request: Request):
    provider = await OAuthProvider.filter(id=provider_id).first()
    if not provider:
        raise HTTPException(404, "服务商不存在")
    if _bool(getattr(settings, "register_enabled", 0)):
        other_enabled = await OAuthProvider.filter(enabled=True).exclude(
            id=provider_id
        ).exists()
        smtp_ready = bool(
            _int_value(getattr(settings, "smtp_enabled", 0))
            and str(getattr(settings, "smtp_host", "") or "").strip()
            and str(getattr(settings, "smtp_from", "") or "").strip()
            and _int_value(getattr(settings, "email_register_verify", 1))
        )
        if not other_enabled and not smtp_ready:
            raise HTTPException(
                400, "删除后注册将没有可用认证方式，请先关闭注册或配置 SMTP"
            )
    await OAuthAccount.filter(provider_id=provider_id).delete()
    await OAuthProvider.filter(id=provider_id).delete()
    await write_log(
        "admin_oauth_provider",
        actor=await _actor_for_log(request),
        request=request,
        detail=f"删除 OAuth 服务商 {provider.slug}",
    )
    return APIResponse(detail={"ok": True})


# ============================================================================
# 管理员账号
# ============================================================================


@admin_account_api.post("/username")
async def update_admin_username(
    data: AdminUsernameRequest,
    request: Request,
    response: Response,
    actor: dict = Depends(admin_required),
):
    from apps.base.auth import get_admin_session_expire_seconds
    from apps.base.utils import ip_limit

    if int(actor.get("id", -1)) != 0:
        raise HTTPException(403, "只有站点管理员可以修改管理员账号")
    ip = ip_limit["login"](request)
    try:
        result = await change_username(
            data.current_password, data.username, request
        )
    except HTTPException as exc:
        if exc.status_code == 400 and str(exc.detail) == "当前密码不正确":
            ip_limit["login"].add_ip(ip)
        raise
    if result.get("token"):
        set_session_cookie(
            response, request, result["token"], get_admin_session_expire_seconds()
        )
    return APIResponse(detail=result)


# ============================================================================
# ip2region
# ============================================================================


@admin_account_api.get("/ip2region/status")
async def get_ip2region_status():
    return APIResponse(detail=ip2region_status())


@admin_account_api.post("/ip2region/update")
async def update_ip2region():
    result = await download_xdb()
    if not result.get("ok"):
        raise HTTPException(502, f"IP 库下载失败: {result.get('errors')}")
    return APIResponse(detail=result)
