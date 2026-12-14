"""账户、认证、配额与审计的核心服务。

本模块只依赖 ORM 与配置，不直接注册路由；HTTP 层在
``apps.base.account_views``（登录/注册/用户中心）和
``apps.admin.account_views``（管理后台）中。
"""
from __future__ import annotations

import datetime
import hashlib
import hmac
import re
import secrets
from dataclasses import dataclass
from typing import Any, Optional, cast

from fastapi import HTTPException, Request, Response
from tortoise.expressions import Case, F, Value, When
from tortoise.functions import Sum

from apps.base.dependencies import get_client_ip
from apps.base.ip_region import lookup_async
from apps.base.mailer import (
    build_code_mail,
    is_valid_email,
    normalize_email,
    send_email,
    smtp_configured,
)
from apps.base.models import (
    AccessLog,
    AuthTicket,
    DailyUsage,
    EmailCode,
    FileCodes,
    KeyValue,
    OAuthAccount,
    OAuthProvider,
    OAuthState,
    User,
)
from apps.base.auth import create_token, verify_token
from core.logger import logger
from core.security import normalize_admin_username
from core.settings import AUTH_POLICY_SAVED_KEY, settings
from core.utils import get_now, hash_password, verify_password

ROLE_ADMIN = "admin"
ROLE_USER = "user"
STATUS_ACTIVE = "active"
STATUS_DISABLED = "disabled"

ADMIN_USER_ID = 0
ADMIN_USERNAME = "admin"  # 兼容旧引用；运行时以 admin_username() 为准
# 控制台会话 Cookie：HttpOnly + SameSite=Lax，脚本不可读。
SESSION_COOKIE = "fcb_session"

# OAuth 首次注册后只签发“仅可设密”的短时会话；设密完成后才换发完整会话。
SCOPE_FULL = "full"
SCOPE_PASSWORD_SETUP = "password_setup"
PASSWORD_SETUP_TTL_SECONDS = 15 * 60
# 受限会话仍可访问的路径：读取自身资料、设置密码、退出。
PASSWORD_SETUP_ALLOWED_PATHS = frozenset(
    {"/auth/me", "/auth/password", "/auth/logout"}
)


def password_setup_required(actor: dict[str, Any] | None) -> bool:
    return bool(actor and actor.get("scope") == SCOPE_PASSWORD_SETUP)


def password_setup_error() -> HTTPException:
    return HTTPException(
        status_code=403,
        detail={
            "code": "PASSWORD_SETUP_REQUIRED",
            "message": "请先设置登录密码或修改临时密码后再使用其他功能",
        },
    )


def request_is_https(request: Request) -> bool:
    if request.url.scheme == "https":
        return True
    forwarded = (request.headers.get("x-forwarded-proto") or "").split(",")[0].strip()
    return forwarded == "https"


def set_session_cookie(
    response: Response, request: Request, token: str, max_age: int
) -> None:
    """登录态写入 HttpOnly Cookie，前端 JS 拿不到 token。"""
    response.set_cookie(
        SESSION_COOKIE,
        token,
        max_age=max(1, int(max_age)),
        httponly=True,
        samesite="lax",
        secure=request_is_https(request),
        path="/",
    )


def clear_session_cookie(response: Response) -> None:
    response.delete_cookie(SESSION_COOKIE, path="/")
RESERVED_USERNAMES = {"admin", "administrator", "root", "system", "support", "guest", "游客"}
USERNAME_RE = re.compile(r"^[A-Za-z0-9_\-一-龥]{2,32}$")
MAX_TOKEN_VERSION = 1_000_000_000

PURPOSE_REGISTER = "register"
PURPOSE_LOGIN = "login"
PURPOSE_RESET = "reset"
EMAIL_CODE_PURPOSES = {PURPOSE_REGISTER, PURPOSE_LOGIN, PURPOSE_RESET}
EMAIL_CODE_MAX_ATTEMPTS = 5

# 连续密码错误达到阈值后临时锁定账号。计数落在 app_users 上，重启/多进程
# 都不会清零；成功登录或管理员重置密码会清除。
LOGIN_MAX_FAILURES = 5
LOGIN_LOCK_MINUTES = 15


# ============================================================================
# 基础工具
# ============================================================================


def _int_setting(name: str, default: int = 0) -> int:
    try:
        return int(getattr(settings, name, default) or default)
    except (TypeError, ValueError):
        return default


def _bool_setting(name: str, default: bool = False) -> bool:
    try:
        return bool(int(getattr(settings, name, int(default)) or 0))
    except (TypeError, ValueError):
        return default


def user_session_expire_seconds() -> int:
    days = _int_setting("user_session_expire_days", 7)
    days = min(max(days, 1), 365)
    return days * 24 * 60 * 60


def today_start(now: Optional[datetime.datetime] = None) -> datetime.datetime:
    now = now or _now_sync()
    return now.replace(hour=0, minute=0, second=0, microsecond=0)


def _now_sync() -> datetime.datetime:
    # get_now 是 async（保持与项目其它模块一致），这里只需要一个同步估算；
    # 数据库查询前会 await get_now() 拿精确值。
    return datetime.datetime.now(datetime.timezone(datetime.timedelta(hours=8)))


def _aware(value: Optional[datetime.datetime]) -> Optional[datetime.datetime]:
    if value is None:
        return None
    if value.tzinfo is None:
        return value.replace(tzinfo=datetime.timezone(datetime.timedelta(hours=8)))
    return value


def is_user_expired(user: User, now: Optional[datetime.datetime] = None) -> bool:
    expire_at = _aware(user.expire_at)
    if expire_at is None:
        return False
    return expire_at <= (now or _now_sync())


def display_name(user: User | None) -> str:
    return user.username if user else admin_username()


# ============================================================================
# 密码 / 用户序列化
# ============================================================================


def admin_username() -> str:
    """当前管理员账号名（初始化时设置，可在控制台修改）。"""
    value = str(getattr(settings, "admin_username", "") or "").strip()
    return value or ADMIN_USERNAME


def validate_admin_username(username: str) -> str:
    try:
        return normalize_admin_username(username)
    except ValueError as exc:
        raise HTTPException(400, str(exc))


def validate_username(username: str) -> str:
    username = str(username or "").strip()
    if not USERNAME_RE.match(username):
        raise HTTPException(400, "用户名需为 2-32 位字母、数字、下划线、连字符或中文")
    if username.lower() in RESERVED_USERNAMES:
        raise HTTPException(400, "该用户名已被系统保留")
    if username.lower() == admin_username().lower():
        raise HTTPException(400, "该用户名已被管理员使用")
    return username


def validate_password(password: str) -> str:
    password = str(password or "")
    min_length = max(6, _int_setting("password_min_length", 8))
    if len(password) < min_length:
        raise HTTPException(400, f"密码至少需要 {min_length} 位")
    if len(password) > 128:
        raise HTTPException(400, "密码不能超过 128 位")
    return password


def serialize_user(user: User, *, include_admin_fields: bool = False) -> dict[str, Any]:
    data: dict[str, Any] = {
        "id": user.id,
        "username": user.username,
        "email": user.email,
        "role": user.role,
        "status": user.status,
        "must_change_password": user.must_change_password,
        "has_password": bool(user.password_hash),
        "expire_at": user.expire_at,
        "is_expired": is_user_expired(user),
        "created_at": user.created_at,
        "last_login_at": user.last_login_at,
        "last_login_ip": user.last_login_ip,
        "last_login_region": user.last_login_region,
        "quota_overrides": {
            "daily_upload_bytes": user.daily_upload_bytes,
            "daily_download_bytes": user.daily_download_bytes,
            "daily_upload_count": user.daily_upload_count,
            "daily_download_count": user.daily_download_count,
            "download_bytes_limit": user.download_bytes_limit,
            "storage_bytes_limit": user.storage_bytes_limit,
        },
        "totals": {
            "upload_bytes": user.upload_bytes_total or 0,
            "download_bytes": user.download_bytes_total or 0,
            "upload_count": user.upload_count_total or 0,
            "download_count": user.download_count_total or 0,
        },
    }
    if include_admin_fields:
        data.update(
            {
                "remark": user.remark,
                "register_ip": user.register_ip,
                "register_region": user.register_region,
                "token_version": user.token_version,
                "failed_login_count": user.failed_login_count or 0,
                "locked_until": user.locked_until,
            }
        )
    return data


def admin_public_account() -> dict[str, Any]:
    return {
        "id": ADMIN_USER_ID,
        "username": admin_username(),
        "email": None,
        "role": ROLE_ADMIN,
        "status": STATUS_ACTIVE,
        "is_admin": True,
        "must_change_password": False,
        "has_password": True,
        "expire_at": None,
        "is_expired": False,
        "quota_overrides": {
            "daily_upload_bytes": None,
            "daily_download_bytes": None,
            "daily_upload_count": None,
            "daily_download_count": None,
        },
        "totals": {
            "upload_bytes": 0,
            "download_bytes": 0,
            "upload_count": 0,
            "download_count": 0,
        },
    }


# ============================================================================
# JWT / actor
# ============================================================================


def create_user_token(
    user: User,
    expires_in: Optional[int] = None,
    *,
    scope: Optional[str] = None,
) -> str:
    """Issue a user JWT.

    OAuth-created accounts have no password yet; until they set one their
    session is limited to the password-setup endpoints (short lived, and the
    one-time exchange ticket behind it has already been consumed).
    """
    if scope is None:
        # OAuth 新账号尚未设置密码，或管理员要求用户登录后改密（包括已有
        # 密码的用户）：在完成设密/改密前只签发受限会话。
        needs_setup = bool(user.must_change_password)
        scope = SCOPE_PASSWORD_SETUP if needs_setup else SCOPE_FULL
    claims: dict[str, Any] = {
        "sub": str(user.id),
        "uid": user.id,
        "role": user.role,
        "ver": user.token_version or 0,
        "is_admin": user.role == ROLE_ADMIN,
        "typ": "user",
    }
    if scope != SCOPE_FULL:
        claims["scope"] = scope
    ttl = expires_in or user_session_expire_seconds()
    if scope == SCOPE_PASSWORD_SETUP:
        ttl = min(ttl, PASSWORD_SETUP_TTL_SECONDS)
    return create_token(claims, expires_in=ttl)


def create_admin_token(expires_in: Optional[int] = None) -> str:
    from apps.base.auth import get_admin_session_expire_seconds

    return create_token(
        {
            "sub": admin_username(),
            "uid": ADMIN_USER_ID,
            "role": ROLE_ADMIN,
            "ver": 0,
            "is_admin": True,
            "typ": "admin",
        },
        expires_in=expires_in or get_admin_session_expire_seconds(),
    )


def _extract_token(request: Request) -> str | None:
    authorization = request.headers.get("authorization") or ""
    if authorization.lower().startswith("bearer "):
        token = authorization.split(" ", 1)[1].strip()
        return token or None
    # 控制台使用 HttpOnly Cookie：脚本读不到 token，XSS 无法外带凭证。
    # 外部客户端仍可用 Authorization: Bearer。
    return request.cookies.get(SESSION_COOKIE) or None


def _unauthorized(detail: str = "未授权或登录已过期") -> HTTPException:
    return HTTPException(status_code=401, detail=detail)


async def _actor_from_payload(payload: dict, request: Request) -> dict[str, Any]:
    ip = get_client_ip(request)
    region = await lookup_async(ip)
    uid = payload.get("uid")
    scope = str(payload.get("scope") or SCOPE_FULL)
    if payload.get("is_admin") and (uid is None or str(uid) == "0"):
        return {
            "id": ADMIN_USER_ID,
            "user_id": ADMIN_USER_ID,
            "username": admin_username(),
            "role": ROLE_ADMIN,
            "is_admin": True,
            "user": None,
            "token": _extract_token(request),
            "ip": ip,
            "region": region,
            "is_guest": False,
            "scope": SCOPE_FULL,
        }

    if uid is None:
        raise _unauthorized()
    try:
        uid_int = int(str(uid))
    except (TypeError, ValueError):
        raise _unauthorized()
    user = await User.filter(id=uid_int).first()
    if not user or user.status != STATUS_ACTIVE:
        raise _unauthorized("账号不存在或已被禁用")
    if int(payload.get("ver", -1)) != int(user.token_version or 0):
        raise _unauthorized("登录状态已失效，请重新登录")
    if is_user_expired(user):
        raise HTTPException(
            status_code=403,
            detail={"code": "ACCOUNT_EXPIRED", "message": "账号已到期，请续期后再操作"},
        )
    # 必须改密的标记以数据库当前状态为准：管理员在会话存活期间设置该标记时
    # 也要立刻收窄旧 token 的权限，而不是只依赖签发时的 scope。
    if user.must_change_password:
        scope = SCOPE_PASSWORD_SETUP
    return {
        "id": user.id,
        "user_id": user.id,
        "username": user.username,
        "role": user.role,
        "is_admin": user.role == ROLE_ADMIN,
        "user": user,
        "token": _extract_token(request),
        "ip": ip,
        "region": region,
        "is_guest": False,
        "scope": scope,
    }


async def resolve_actor(request: Request, *, allow_expired: bool = False) -> dict[str, Any] | None:
    token = _extract_token(request)
    if not token:
        return None
    try:
        payload = verify_token(token)
    except ValueError as exc:
        raise _unauthorized(str(exc))
    try:
        return await _actor_from_payload(payload, request)
    except HTTPException as exc:
        if allow_expired and exc.status_code == 403:
            detail = exc.detail
            if isinstance(detail, dict) and detail.get("code") == "ACCOUNT_EXPIRED":
                # 账号到期仍允许访问“查看资料/续期”这类只读接口。
                uid = payload.get("uid")
                try:
                    uid_int = int(str(uid)) if uid is not None else 0
                except (TypeError, ValueError):
                    raise _unauthorized()
                user = await User.filter(id=uid_int).first() if uid_int else None
                return {
                    "id": user.id if user else uid_int,
                    "user_id": user.id if user else uid_int,
                    "username": user.username if user else "",
                    "role": user.role if user else ROLE_USER,
                    "is_admin": bool(user and user.role == ROLE_ADMIN),
                    "user": user,
                    "token": token,
                    "ip": get_client_ip(request),
                    "region": await lookup_async(get_client_ip(request)),
                    "is_guest": False,
                    "is_expired": True,
                    "scope": (
                        SCOPE_PASSWORD_SETUP
                        if user and user.must_change_password
                        else str(payload.get("scope") or SCOPE_FULL)
                    ),
                }
        raise


def guest_actor(request: Request, region: str = "") -> dict[str, Any]:
    return {
        "id": None,
        "user_id": None,
        "username": "游客",
        "role": "guest",
        "is_admin": False,
        "user": None,
        "token": None,
        "ip": get_client_ip(request),
        "region": region,
        "is_guest": True,
    }


async def optional_actor(request: Request) -> dict[str, Any] | None:
    return await resolve_actor(request)


async def required_actor(request: Request) -> dict[str, Any]:
    # 允许已到期用户进入用户中心查看资料并自助续期；上传/下载路径会在
    # enforce_*_quota 中再次校验到期状态。
    actor = await resolve_actor(request, allow_expired=True)
    if not actor:
        raise _unauthorized()
    if password_setup_required(actor) and (
        request.url.path.rstrip("/") not in PASSWORD_SETUP_ALLOWED_PATHS
    ):
        raise password_setup_error()
    return actor


async def share_required_login(request: Request):
    """上传门控：登录用户直接通过；游客由 ``open_upload`` 决定。

    返回值现在携带上传者信息，分享路由用它把文件归属到用户。
    """
    try:
        actor = await resolve_actor(request)
    except HTTPException as exc:
        # 游客上传开放时，失效的旧登录态不应阻止上传（客户端可先退出再上传）。
        if not _bool_setting("open_upload", True):
            raise
        if exc.status_code not in {401, 403}:
            raise
        actor = None
    if actor:
        # 受限会话（OAuth 新账号尚未设密）不能借游客上传绕过设密门控。
        if password_setup_required(actor):
            raise password_setup_error()
        return actor
    if _bool_setting("open_upload", True):
        ip = get_client_ip(request)
        return guest_actor(request, await lookup_async(ip))
    raise HTTPException(
        status_code=403,
        detail={"code": "LOGIN_REQUIRED", "message": "本站已关闭游客上传，请登录后再上传"},
    )


async def download_actor(request: Request):
    try:
        actor = await resolve_actor(request)
    except HTTPException as exc:
        # 下载身份是可选的：到期/失效的登录态不应阻止“游客可下载”的站点。
        # 一旦开启 download_require_login，则必须携带有效登录态。
        if _bool_setting("download_require_login", False):
            raise
        if exc.status_code not in {401, 403}:
            raise
        actor = None
    if actor:
        if password_setup_required(actor):
            raise password_setup_error()
        return actor
    if _bool_setting("download_require_login", False):
        raise HTTPException(
            status_code=403,
            detail={"code": "LOGIN_REQUIRED", "message": "本站已开启取件登录验证，请先登录"},
        )
    ip = get_client_ip(request)
    return guest_actor(request, await lookup_async(ip))


# ============================================================================
# 配额
# ============================================================================


def effective_limit(actor: dict[str, Any] | None, key: str) -> int:
    """返回配额值：0 表示不限。"""
    if not actor or actor.get("is_guest"):
        return 0
    user: User | None = actor.get("user")
    if not user or user.role == ROLE_ADMIN or actor.get("id") == ADMIN_USER_ID:
        return 0
    override = getattr(user, key, None)
    if override is not None:
        try:
            return max(0, int(override))
        except (TypeError, ValueError):
            return 0
    return max(0, _int_setting(f"default_{key}", 0))


async def owned_storage_bytes(user_id: int) -> int:
    """该用户当前占用的存储字节数（不含 NAS 本地引用分享）。"""
    from apps.base.quota import owned_storage_queryset

    rows = (
        await owned_storage_queryset(FileCodes.filter(owner_id=user_id))
        .annotate(total=Sum("size"))
        .values("total")
    )
    return int(rows[0]["total"] or 0) if rows else 0


async def get_or_create_usage(user_id: int, day: Optional[datetime.date] = None) -> DailyUsage:
    now = await get_now()
    day = day or now.date()
    usage = await DailyUsage.filter(user_id=user_id, day=day).first()
    if usage:
        return usage
    try:
        return await DailyUsage.create(user_id=user_id, day=day)
    except Exception:
        # 并发首请求可能同时尝试创建当日用量行，唯一约束冲突后回读即可。
        usage = await DailyUsage.filter(user_id=user_id, day=day).first()
        if usage:
            return usage
        raise


def usage_to_dict(usage: DailyUsage | None) -> dict[str, int]:
    if usage is None:
        return {
            "upload_bytes": 0,
            "download_bytes": 0,
            "upload_count": 0,
            "download_count": 0,
        }
    return {
        "upload_bytes": usage.upload_bytes or 0,
        "download_bytes": usage.download_bytes or 0,
        "upload_count": usage.upload_count or 0,
        "download_count": usage.download_count or 0,
    }


async def get_usage_snapshot(user_id: int | None) -> dict[str, Any]:
    if user_id is None:
        return {
            "usage": usage_to_dict(None),
            "limits": {
                "upload_bytes": 0,
                "download_bytes": 0,
                "upload_count": 0,
                "download_count": 0,
            },
            "lifetime": {
                "download_bytes": 0,
                "download_limit": 0,
                "storage_used": 0,
                "storage_limit": 0,
            },
        }
    usage = await get_or_create_usage(user_id)
    actor: dict[str, Any] = {
        "id": user_id,
        "is_guest": False,
        "user": await User.filter(id=user_id).first(),
    }
    limits = {
        "upload_bytes": effective_limit(actor, "daily_upload_bytes"),
        "download_bytes": effective_limit(actor, "daily_download_bytes"),
        "upload_count": effective_limit(actor, "daily_upload_count"),
        "download_count": effective_limit(actor, "daily_download_count"),
    }
    user = actor.get("user")
    lifetime = {
        "download_bytes": int(user.download_bytes_total or 0) if user else 0,
        "download_limit": effective_limit(actor, "download_bytes_limit"),
        "storage_used": await owned_storage_bytes(user_id),
        "storage_limit": effective_limit(actor, "storage_bytes_limit"),
    }
    return {"usage": usage_to_dict(usage), "limits": limits, "lifetime": lifetime}


_CASE_ZERO = cast(Any, Value(0))


def _quota_error(label: str, limit: int, used: int = 0) -> HTTPException:
    return HTTPException(
        status_code=429,
        detail={
            "code": "QUOTA_EXCEEDED",
            "message": f"今日{label}额度已用完（上限 {limit}），请明日再试或联系管理员",
            "limit": limit,
            "used": max(0, int(used)),
        },
    )


def _total_quota_error(limit: int) -> HTTPException:
    return HTTPException(
        status_code=429,
        detail={
            "code": "TOTAL_QUOTA_EXCEEDED",
            "message": (
                f"当前账号的累计下载流量已达上限（{limit} 字节），"
                "请联系管理员调整"
            ),
            "limit": limit,
        },
    )


def _actor_is_admin(actor: dict[str, Any]) -> bool:
    user = actor.get("user")
    return bool(actor.get("is_admin")) or bool(
        user is not None and user.role == ROLE_ADMIN
    )


def upload_storage_limit(actor: dict[str, Any] | None) -> int:
    """该本次上传请求需要遵守的个人存储上限；0 表示不限制。"""
    if not actor or actor.get("is_guest") or _actor_is_admin(actor):
        return 0
    if actor.get("user") is None:
        return 0
    return effective_limit(actor, "storage_bytes_limit")


@dataclass
class QuotaReservation:
    """已原子扣减的配额占用；失败时用 release_* 归还。"""

    user_id: int
    usage_id: int
    kind: str  # "upload" | "download"
    bytes: int = 0
    count: int = 0
    lifetime_bytes: int = 0
    lifetime_count: int = 0
    released: bool = False


async def _release_reservation(reservation: QuotaReservation | None) -> None:
    if reservation is None or reservation.released:
        return
    reservation.released = True
    if reservation.kind == "upload":
        await DailyUsage.filter(id=reservation.usage_id).update(
            upload_bytes=Case(
                When(
                    upload_bytes__gte=reservation.bytes,
                    then=F("upload_bytes") - reservation.bytes,
                ),
                default=_CASE_ZERO,
            ),
            upload_count=Case(
                When(
                    upload_count__gte=reservation.count,
                    then=F("upload_count") - reservation.count,
                ),
                default=_CASE_ZERO,
            ),
        )
    else:
        await DailyUsage.filter(id=reservation.usage_id).update(
            download_bytes=Case(
                When(
                    download_bytes__gte=reservation.bytes,
                    then=F("download_bytes") - reservation.bytes,
                ),
                default=_CASE_ZERO,
            ),
            download_count=Case(
                When(
                    download_count__gte=reservation.count,
                    then=F("download_count") - reservation.count,
                ),
                default=_CASE_ZERO,
            ),
        )
    if reservation.kind == "download" and reservation.lifetime_count:
        await User.filter(id=reservation.user_id).update(
            download_bytes_total=Case(
                When(
                    download_bytes_total__gte=reservation.lifetime_bytes,
                    then=F("download_bytes_total") - reservation.lifetime_bytes,
                ),
                default=_CASE_ZERO,
            ),
            download_count_total=Case(
                When(
                    download_count_total__gte=reservation.lifetime_count,
                    then=F("download_count_total") - reservation.lifetime_count,
                ),
                default=_CASE_ZERO,
            ),
        )


async def release_upload_quota(reservation: QuotaReservation | None) -> None:
    if reservation is not None and reservation.kind == "upload":
        await _release_reservation(reservation)


async def release_download_quota(reservation: QuotaReservation | None) -> None:
    if reservation is not None and reservation.kind == "download":
        await _release_reservation(reservation)


async def enforce_upload_quota(
    actor: dict[str, Any] | None, size: int, *, reserve: bool = True
) -> QuotaReservation | None:
    """准入并（默认）原子预留当次上传的每日配额。

    ``reserve=False`` 仅用于分片/预签名初始化阶段的前置检查，不扣减用量；
    真正生成分享记录时再以 ``reserve=True`` 原子占用，失败后释放。
    """
    if not actor or actor.get("is_guest"):
        return None
    user = actor.get("user")
    is_admin = _actor_is_admin(actor)
    if not is_admin and user is not None and is_user_expired(user):
        raise HTTPException(403, "账号已到期，请续期后再上传")
    user_id = actor.get("user_id")
    if user_id is None:
        user_id = actor.get("id")
    if user_id is None:
        return None
    size = max(0, int(size))
    byte_limit = 0 if is_admin else effective_limit(actor, "daily_upload_bytes")
    count_limit = 0 if is_admin else effective_limit(actor, "daily_upload_count")
    now = await get_now()

    if not reserve:
        usage = await DailyUsage.filter(user_id=user_id, day=now.date()).first()
        used_bytes = int(usage.upload_bytes or 0) if usage else 0
        used_count = int(usage.upload_count or 0) if usage else 0
        if byte_limit and used_bytes + size > byte_limit:
            raise _quota_error("上传流量", byte_limit, used_bytes)
        if count_limit and used_count + 1 > count_limit:
            raise _quota_error("上传次数", count_limit, used_count)
        return None

    usage = await get_or_create_usage(user_id, now.date())
    filters: dict[str, Any] = {"id": usage.id}
    if byte_limit:
        remaining = byte_limit - size
        if remaining < 0:
            raise _quota_error(
                "上传流量", byte_limit, int(usage.upload_bytes or 0)
            )
        filters["upload_bytes__lte"] = remaining
    if count_limit:
        if count_limit < 1:
            raise _quota_error(
                "上传次数", count_limit, int(usage.upload_count or 0)
            )
        filters["upload_count__lte"] = count_limit - 1

    updated = await DailyUsage.filter(**filters).update(
        upload_bytes=F("upload_bytes") + size,
        upload_count=F("upload_count") + 1,
    )
    if not updated:
        fresh = await DailyUsage.filter(id=usage.id).first() or usage
        if byte_limit and int(fresh.upload_bytes or 0) + size > byte_limit:
            raise _quota_error(
                "上传流量", byte_limit, int(fresh.upload_bytes or 0)
            )
        raise _quota_error(
            "上传次数", count_limit, int(fresh.upload_count or 0)
        )

    reservation = QuotaReservation(
        user_id=user_id,
        usage_id=usage.id,
        kind="upload",
        bytes=size,
        count=1,
    )
    return reservation


async def enforce_download_quota(
    actor: dict[str, Any] | None, size: int
) -> QuotaReservation | None:
    """准入并原子预留当次下载的每日配额与累计下载流量。"""
    if not actor or actor.get("is_guest"):
        return None
    user = actor.get("user")
    is_admin = _actor_is_admin(actor)
    if not is_admin and user is not None and is_user_expired(user):
        raise HTTPException(403, "账号已到期，请续期后再下载")
    user_id = actor.get("user_id")
    if user_id is None:
        user_id = actor.get("id")
    if user_id is None:
        return None
    size = max(0, int(size))
    byte_limit = 0 if is_admin else effective_limit(actor, "daily_download_bytes")
    count_limit = 0 if is_admin else effective_limit(actor, "daily_download_count")
    now = await get_now()
    usage = await get_or_create_usage(user_id, now.date())
    filters: dict[str, Any] = {"id": usage.id}
    if byte_limit:
        remaining = byte_limit - size
        if remaining < 0:
            raise _quota_error(
                "下载流量", byte_limit, int(usage.download_bytes or 0)
            )
        filters["download_bytes__lte"] = remaining
    if count_limit:
        if count_limit < 1:
            raise _quota_error(
                "下载次数", count_limit, int(usage.download_count or 0)
            )
        filters["download_count__lte"] = count_limit - 1

    updated = await DailyUsage.filter(**filters).update(
        download_bytes=F("download_bytes") + size,
        download_count=F("download_count") + 1,
    )
    if not updated:
        fresh = await DailyUsage.filter(id=usage.id).first() or usage
        if byte_limit and int(fresh.download_bytes or 0) + size > byte_limit:
            raise _quota_error(
                "下载流量", byte_limit, int(fresh.download_bytes or 0)
            )
        raise _quota_error(
            "下载次数", count_limit, int(fresh.download_count or 0)
        )

    reservation = QuotaReservation(
        user_id=user_id,
        usage_id=usage.id,
        kind="download",
        bytes=size,
        count=1,
    )
    if user is not None:
        total_limit = 0 if is_admin else effective_limit(actor, "download_bytes_limit")
        user_filters: dict[str, Any] = {"id": user.id}
        if total_limit:
            remaining_total = total_limit - size
            if remaining_total < 0:
                await _release_reservation(reservation)
                raise _total_quota_error(total_limit)
            user_filters["download_bytes_total__lte"] = remaining_total
        try:
            user_updated = await User.filter(**user_filters).update(
                download_bytes_total=F("download_bytes_total") + size,
                download_count_total=F("download_count_total") + 1,
            )
        except Exception:
            await _release_reservation(reservation)
            raise
        if not user_updated:
            await _release_reservation(reservation)
            raise _total_quota_error(total_limit)
        reservation.lifetime_bytes = size
        reservation.lifetime_count = 1
    return reservation


async def _bump_usage(
    user_id: int,
    *,
    upload_bytes: int = 0,
    download_bytes: int = 0,
    upload_count: int = 0,
    download_count: int = 0,
) -> None:
    now = await get_now()
    usage, _ = await DailyUsage.get_or_create(user_id=user_id, day=now.date())
    # 使用 SQL 自增，避免并发上传/下载时读-改-写丢失计数。
    await DailyUsage.filter(id=usage.id).update(
        upload_bytes=F("upload_bytes") + upload_bytes,
        download_bytes=F("download_bytes") + download_bytes,
        upload_count=F("upload_count") + upload_count,
        download_count=F("download_count") + download_count,
    )


async def _bump_user_totals(
    user_id: int,
    *,
    upload_bytes: int = 0,
    download_bytes: int = 0,
    upload_count: int = 0,
    download_count: int = 0,
) -> None:
    await User.filter(id=user_id).update(
        upload_bytes_total=F("upload_bytes_total") + upload_bytes,
        download_bytes_total=F("download_bytes_total") + download_bytes,
        upload_count_total=F("upload_count_total") + upload_count,
        download_count_total=F("download_count_total") + download_count,
    )


# ============================================================================
# 审计日志
# ============================================================================


async def write_log(
    kind: str,
    *,
    actor: dict[str, Any] | None = None,
    request: Request | None = None,
    file_code: str | None = None,
    file_name: str | None = None,
    file_size: int = 0,
    file_type: str | None = None,
    status: str = "ok",
    detail: str | None = None,
    ip: str | None = None,
    region: str | None = None,
) -> None:
    if actor is None:
        actor = {}
    user_agent = ""
    if request is not None:
        user_agent = (request.headers.get("user-agent") or "")[:255]
    try:
        await AccessLog.create(
            kind=kind,
            user_id=actor.get("user_id"),
            username=actor.get("username"),
            file_code=file_code,
            file_name=(file_name or "")[:255] or None,
            file_size=max(0, int(file_size or 0)),
            file_type=(file_type or "")[:32] or None,
            ip=(ip if ip is not None else actor.get("ip") or "")[:64] or None,
            region=(region if region is not None else actor.get("region") or "")[:255]
            or None,
            user_agent=user_agent or None,
            status=status,
            detail=(detail or "")[:1000] or None,
        )
    except Exception:  # noqa: BLE001 - 审计失败不能影响业务
        logger.warning("写入审计日志失败 kind=%s", kind, exc_info=True)


async def record_upload(
    actor: dict[str, Any] | None,
    *,
    request: Request,
    file_code: str,
    file_name: str,
    size: int,
    file_type: str = "file",
    quota_reservation: QuotaReservation | None = None,
) -> None:
    await write_log(
        "upload",
        actor=actor,
        request=request,
        file_code=file_code,
        file_name=file_name,
        file_size=size,
        file_type=file_type,
    )
    user_id = None if not actor or actor.get("is_guest") else actor.get("user_id")
    if user_id is None:
        return
    if quota_reservation is None:
        # 兼容未走配额预留的调用方；正常上传路径已在 enforce_upload_quota
        # 原子扣减每日用量，这里只补充累计统计。
        await _bump_usage(user_id, upload_bytes=size, upload_count=1)
    if user_id > 0:
        await _bump_user_totals(user_id, upload_bytes=size, upload_count=1)


async def record_download(
    actor: dict[str, Any] | None,
    *,
    request: Request,
    file_code: str,
    file_name: str,
    size: int,
    file_type: str = "file",
    status: str = "ok",
    quota_reservation: QuotaReservation | None = None,
) -> None:
    await write_log(
        "download",
        actor=actor,
        request=request,
        file_code=file_code,
        file_name=file_name,
        file_size=size,
        file_type=file_type,
        status=status,
    )
    user_id = None if not actor or actor.get("is_guest") else actor.get("user_id")
    if user_id is None:
        return
    if quota_reservation is not None:
        # 每日用量与累计下载量已在 enforce_download_quota 中原子计入。
        return
    await _bump_usage(user_id, download_bytes=size, download_count=1)
    if user_id > 0:
        await _bump_user_totals(user_id, download_bytes=size, download_count=1)


# ============================================================================
# 登录 / 注册 / 续期
# ============================================================================


def _token_response(user: User | None, token: str, expires_in: int) -> dict[str, Any]:
    payload = verify_token(token)
    account = serialize_user(user) if user else admin_public_account()
    return {
        "token": token,
        "token_type": "Bearer",
        "expires_at": payload.get("exp"),
        "expires_in": expires_in,
        "user": account,
        "is_admin": bool(user.role == ROLE_ADMIN) if user else True,
    }


def _looks_like_admin_account(account: str) -> bool:
    value = account.strip().lower()
    if not value:
        return False
    name = admin_username().lower()
    if value == name:
        return True
    # 兼容旧别名：仅在管理员仍使用默认名称时生效，改名后不会留下后门。
    return name == ADMIN_USERNAME and value == "administrator"


async def verify_admin_password(password: str) -> bool:
    return verify_password(password, str(getattr(settings, "admin_token", "") or ""))


_DUMMY_PASSWORD_HASH: Optional[str] = None


def _dummy_password_hash() -> str:
    """账号不存在时也做一次等价的 scrypt 校验，避免用响应时间枚举账号。"""
    global _DUMMY_PASSWORD_HASH
    if _DUMMY_PASSWORD_HASH is None:
        _DUMMY_PASSWORD_HASH = hash_password("fcb-timing-equalizer")
    return _DUMMY_PASSWORD_HASH


async def _register_login_failure(user: User, now: datetime.datetime) -> None:
    attempts = int(user.failed_login_count or 0) + 1
    if attempts >= LOGIN_MAX_FAILURES:
        await User.filter(id=user.id).update(
            failed_login_count=0,
            locked_until=now + datetime.timedelta(minutes=LOGIN_LOCK_MINUTES),
        )
        raise HTTPException(
            423, f"登录失败次数过多，账号已锁定 {LOGIN_LOCK_MINUTES} 分钟"
        )
    await User.filter(id=user.id).update(failed_login_count=attempts)


def _lock_error_message(user: User, now: datetime.datetime) -> str:
    locked_until = _aware(user.locked_until)
    remaining = 1
    if locked_until is not None:
        remaining = max(
            1, int((locked_until - now).total_seconds() // 60) + 1
        )
    return f"账号已临时锁定，请 {remaining} 分钟后再试"


async def login_with_password(
    account: str, password: str, request: Request, *, record_ip: bool = True
) -> dict[str, Any]:
    account = str(account or "").strip()
    password = str(password or "")
    if not account:
        raise HTTPException(400, "请输入用户名或邮箱")

    # 管理员：账号名 admin 或直接返回管理员身份。管理员始终可以密码登录，
    # 避免关闭普通用户密码登录后把自己锁在门外。
    if _looks_like_admin_account(account):
        if not await verify_admin_password(password):
            await write_log("login", request=request, status="fail", detail="管理员密码错误")
            raise HTTPException(401, "密码错误")
        # 管理员沿用 admin_session_expire 配置，和旧管理端保持一致。
        from apps.base.auth import get_admin_session_expire_seconds

        expires_in = get_admin_session_expire_seconds()
        token = create_admin_token(expires_in=expires_in)
        await write_log(
            "login",
            actor={"username": admin_username(), "ip": get_client_ip(request)},
            request=request,
            detail="管理员登录",
        )
        return _token_response(None, token, expires_in)

    if not _bool_setting("password_login_enabled", True):
        raise HTTPException(403, "密码登录已被管理员关闭")
    is_email_account = is_valid_email(normalize_email(account))
    if is_email_account and not _bool_setting("email_login_enabled", True):
        raise HTTPException(403, "邮箱密码登录已关闭，请使用用户名或 OAuth 登录")

    user = await User.filter(username=account).first()
    if not user and is_email_account:
        user = await User.filter(email=normalize_email(account)).first()

    now = await get_now()
    if user and user.locked_until and (_aware(user.locked_until) or now) > now:
        raise HTTPException(423, _lock_error_message(user, now))

    if user and user.password_hash:
        password_ok = verify_password(password, user.password_hash)
    else:
        # 账号不存在也执行一次哈希校验，响应时间不暴露账号是否存在。
        verify_password(password, _dummy_password_hash())
        password_ok = False
    if not user or not password_ok:
        if user:
            await _register_login_failure(user, now)
        await write_log("login", request=request, status="fail", detail=f"账号: {account[:64]}")
        raise HTTPException(401, "账号或密码错误")
    if user.status != STATUS_ACTIVE:
        raise HTTPException(403, "账号已被禁用")

    expires_in = user_session_expire_seconds()
    token = create_user_token(user, expires_in=expires_in)
    if user.failed_login_count or user.locked_until:
        await User.filter(id=user.id).update(
            failed_login_count=0, locked_until=None
        )
        user = await User.get(id=user.id)
    if record_ip:
        ip = get_client_ip(request)
        await User.filter(id=user.id).update(
            last_login_at=now,
            last_login_ip=ip[:64],
            last_login_region=(await lookup_async(ip))[:255] or None,
        )
        user = await User.get(id=user.id)
    await write_log(
        "login",
        actor={"user_id": user.id, "username": user.username, "ip": get_client_ip(request)},
        request=request,
        detail="密码登录",
    )
    return _token_response(user, token, expires_in)


async def register_user(
    *,
    username: str,
    email: str,
    password: str,
    code: str,
    request: Request,
) -> dict[str, Any]:
    if not _bool_setting("register_enabled", False):
        raise HTTPException(403, "本站未开放注册")
    username = validate_username(username)
    password = validate_password(password)
    email = normalize_email(email)
    if not is_valid_email(email):
        raise HTTPException(400, "邮箱格式不正确")

    # 邮箱注册必须走验证码；若管理员关闭邮箱验证或未配置 SMTP，则只能通过
    # OAuth 注册（管理端保存时会强制至少保留一种有效注册方式）。
    if not _bool_setting("email_register_verify", True) or not smtp_configured():
        raise HTTPException(403, "邮箱注册未启用，请使用 OAuth 第三方账号登录/注册")
    await verify_email_code(email, code, PURPOSE_REGISTER)

    if await User.filter(username=username).exists():
        raise HTTPException(409, "该用户名已被占用")
    if await User.filter(email=email).exists():
        raise HTTPException(409, "该邮箱已被注册")

    now = await get_now()
    valid_days = _int_setting("default_user_valid_days", 30)
    ip = get_client_ip(request)
    user = await User.create(
        username=username,
        email=email,
        password_hash=hash_password(password),
        role=ROLE_USER,
        status=STATUS_ACTIVE,
        expire_at=(now + datetime.timedelta(days=valid_days)) if valid_days > 0 else None,
        register_ip=ip[:64],
        register_region=(await lookup_async(ip))[:255] or None,
        last_login_at=now,
        last_login_ip=ip[:64],
        last_login_region=(await lookup_async(ip))[:255] or None,
    )
    await write_log(
        "register",
        actor={"user_id": user.id, "username": user.username, "ip": ip},
        request=request,
        detail=f"邮箱注册: {email}",
    )
    token = create_user_token(user)
    return _token_response(user, token, user_session_expire_seconds())


async def login_with_email_code(
    email: str, code: str, request: Request
) -> dict[str, Any]:
    if not _bool_setting("email_code_login_enabled", False):
        raise HTTPException(403, "邮箱验证码登录未开启")
    email = normalize_email(email)
    await verify_email_code(email, code, PURPOSE_LOGIN)
    user = await User.filter(email=email).first()
    if not user:
        raise HTTPException(404, "该邮箱尚未注册")
    if user.status != STATUS_ACTIVE:
        raise HTTPException(403, "账号已被禁用")
    token = create_user_token(user)
    ip = get_client_ip(request)
    await User.filter(id=user.id).update(
        # 邮箱验证码登录证明邮箱归属，同时解除密码失败锁定。
        failed_login_count=0,
        locked_until=None,
        last_login_at=await get_now(),
        last_login_ip=ip[:64],
        last_login_region=(await lookup_async(ip))[:255] or None,
    )
    user = await User.get(id=user.id)
    await write_log(
        "login",
        actor={"user_id": user.id, "username": user.username, "ip": ip},
        request=request,
        detail="邮箱验证码登录",
    )
    return _token_response(user, token, user_session_expire_seconds())


async def renew_user(user: User, days: int | None = None) -> dict[str, Any]:
    if not _bool_setting("self_renew_enabled", True):
        raise HTTPException(403, "管理员已关闭自助续期，请联系管理员")
    if user.expire_at is None:
        raise HTTPException(409, "账号永久有效，无需续期")
    max_days = _int_setting("max_user_valid_days", 365)
    renew_days = _int_setting("renew_days", 30) or 30
    try:
        requested = int(days) if days is not None else renew_days
    except (TypeError, ValueError):
        raise HTTPException(400, "续期天数格式错误")
    requested = max(1, min(requested, max_days or 3650))

    now = await get_now()
    current = _aware(user.expire_at)
    base = max(now, current) if current else now
    cap = (now + datetime.timedelta(days=max_days)) if max_days > 0 else None
    if cap is not None and current is not None and current >= cap - datetime.timedelta(seconds=1):
        raise HTTPException(409, "账号已达到最大有效期，无法继续续期")
    new_expire = base + datetime.timedelta(days=requested)
    if cap is not None:
        new_expire = min(new_expire, cap)
    if current is not None and new_expire <= current:
        raise HTTPException(409, "账号已达到最大有效期，无法继续续期")

    await User.filter(id=user.id).update(expire_at=new_expire)
    await write_log(
        "renew",
        actor={"user_id": user.id, "username": user.username},
        detail=f"有效期延长至 {new_expire.isoformat()}",
    )
    return {
        "expire_at": new_expire,
        "days_added": max(0, (new_expire - base).days),
        "max_user_valid_days": max_days,
    }


async def change_user_password(user: User, current_password: str, new_password: str) -> dict:
    if not user.password_hash:
        # OAuth-only 账号首次设置密码
        if current_password:
            raise HTTPException(400, "当前账号尚未设置密码")
    elif not verify_password(current_password, user.password_hash):
        raise HTTPException(400, "当前密码不正确")
    new_password = validate_password(new_password)
    if (
        user.password_hash
        and user.must_change_password
        and new_password == current_password
    ):
        raise HTTPException(400, "新密码不能与临时密码相同")
    await User.filter(id=user.id).update(
        password_hash=hash_password(new_password),
        must_change_password=False,
        token_version=(user.token_version or 0) + 1,
    )
    user = await User.get(id=user.id)
    token = create_user_token(user)
    return {"user": serialize_user(user), "token": token}


async def admin_change_password(current_password: str, new_password: str) -> dict:
    if not await verify_admin_password(current_password):
        raise HTTPException(400, "当前密码不正确")
    new_password = validate_password(new_password)
    from core.security import generate_jwt_secret

    # 运行时导入避免 base → admin 的模块级反向依赖。
    from apps.admin.config_service import keyvalue_write_lock

    async with keyvalue_write_lock:
        record = await KeyValue.filter(key="settings").first()
        if not record:
            raise HTTPException(500, "系统配置不存在")
        stored = dict(record.value or {})
        stored["admin_token"] = hash_password(new_password)
        # 与旧管理端一致：修改管理员密码后轮换 JWT 密钥，强制所有会话重新登录。
        stored["jwt_secret"] = generate_jwt_secret()
        record.value = stored
        await record.save()
    settings.admin_token = stored["admin_token"]
    settings.jwt_secret = stored["jwt_secret"]
    token = create_admin_token()
    return {"token": token, "user": admin_public_account()}


async def change_admin_username(
    current_password: str, new_username: str, request: Request | None = None
) -> dict:
    """修改管理员账号名；需要当前密码确认。

    改名后轮换 JWT 密钥，所有旧会话（包括其他设备）立即失效，并返回新
    token 供当前浏览器续用。
    """
    if not await verify_admin_password(current_password):
        raise HTTPException(400, "当前密码不正确")
    username = validate_admin_username(new_username)
    if username.lower() == admin_username().lower():
        return {"token": None, "user": admin_public_account()}
    existing = await User.filter(username__iexact=username).first()
    if existing:
        raise HTTPException(409, "该账号名已被普通用户占用")

    from core.security import generate_jwt_secret

    from apps.admin.config_service import keyvalue_write_lock

    async with keyvalue_write_lock:
        record = await KeyValue.filter(key="settings").first()
        if not record:
            raise HTTPException(500, "系统配置不存在")
        stored = dict(record.value or {})
        stored["admin_username"] = username
        stored["jwt_secret"] = generate_jwt_secret()
        record.value = stored
        await record.save()
    settings.admin_username = username
    settings.jwt_secret = stored["jwt_secret"]
    token = create_admin_token()
    await write_log(
        "admin_username_change",
        request=request,
        detail=f"管理员账号改为 {username}",
    )
    return {"token": token, "user": admin_public_account()}


# ============================================================================
# 邮箱验证码
# ============================================================================


def _code_hash(email: str, purpose: str, code: str) -> str:
    secret = str(getattr(settings, "jwt_secret", "") or "").encode()
    digest = hmac.new(
        secret, f"{purpose}:{email}:{code}".encode(), hashlib.sha256
    ).hexdigest()
    return digest


async def create_and_send_email_code(
    email: str, purpose: str, request: Request
) -> dict[str, Any]:
    email = normalize_email(email)
    if not is_valid_email(email):
        raise HTTPException(400, "邮箱格式不正确")
    if purpose not in EMAIL_CODE_PURPOSES:
        raise HTTPException(400, "验证码用途不正确")
    if not smtp_configured():
        raise HTTPException(503, "管理员尚未配置 SMTP，无法发送验证码")
    if purpose == PURPOSE_REGISTER and not _bool_setting("register_enabled", False):
        raise HTTPException(403, "本站未开放注册")
    if purpose == PURPOSE_LOGIN and not _bool_setting("email_code_login_enabled", False):
        raise HTTPException(403, "邮箱验证码登录未开启")

    now = await get_now()
    cooldown = max(0, _int_setting("email_code_cooldown_seconds", 60))
    daily_limit = max(1, _int_setting("email_code_daily_limit", 10))
    last = (
        await EmailCode.filter(email=email, purpose=purpose)
        .order_by("-created_at")
        .first()
    )
    if last:
        last_created = _aware(last.created_at)
        if last_created and (now - last_created).total_seconds() < cooldown:
            wait = int(cooldown - (now - last_created).total_seconds())
            raise HTTPException(429, f"发送过于频繁，请 {max(1, wait)} 秒后再试")
    start = today_start(now)
    sent_today = await EmailCode.filter(
        email=email, purpose=purpose, created_at__gte=start
    ).count()
    if sent_today >= daily_limit:
        raise HTTPException(429, "今日验证码发送次数已达上限")

    code = f"{secrets.randbelow(1_000_000):06d}"
    ttl = max(60, _int_setting("email_code_ttl_seconds", 600))
    row = await EmailCode.create(
        email=email,
        code_hash=_code_hash(email, purpose, code),
        purpose=purpose,
        expires_at=now + datetime.timedelta(seconds=ttl),
        ip=get_client_ip(request)[:64],
    )
    site_name = str(getattr(settings, "name", "FileCodeBox"))
    subject, text, html = build_code_mail(site_name, code, purpose)
    try:
        await send_email(email, subject, text, html)
    except Exception as exc:
        await row.delete()
        logger.warning("发送验证码邮件失败: %s", exc)
        # 不把 SMTP 内部错误（主机名、认证细节）返回给客户端。
        raise HTTPException(502, "验证码邮件发送失败，请稍后重试")
    return {"ok": True, "expires_in": ttl, "cooldown": cooldown}


async def verify_email_code(email: str, code: str, purpose: str) -> None:
    email = normalize_email(email)
    code = str(code or "").strip()
    if not code:
        raise HTTPException(400, "请输入邮箱验证码")
    row = (
        await EmailCode.filter(email=email, purpose=purpose, used=False)
        .order_by("-created_at")
        .first()
    )
    if not row:
        raise HTTPException(400, "验证码不存在或已使用，请重新获取")
    if _aware(row.expires_at) < await get_now():
        raise HTTPException(400, "验证码已过期，请重新获取")
    if (row.attempts or 0) >= EMAIL_CODE_MAX_ATTEMPTS:
        await EmailCode.filter(id=row.id).update(used=True)
        raise HTTPException(400, "验证码尝试次数过多，请重新获取")
    if not hmac.compare_digest(row.code_hash, _code_hash(email, purpose, code)):
        await EmailCode.filter(id=row.id).update(attempts=(row.attempts or 0) + 1)
        raise HTTPException(400, "验证码不正确")
    await EmailCode.filter(id=row.id).update(used=True)


# ============================================================================
# OAuth
# ============================================================================


def serialize_provider(provider: OAuthProvider, *, reveal_secret: bool = False) -> dict:
    return {
        "id": provider.id,
        "slug": provider.slug,
        "name": provider.name,
        "enabled": provider.enabled,
        "client_id": provider.client_id,
        "client_secret": provider.client_secret if reveal_secret else ("••••••••" if provider.client_secret else ""),
        "has_client_secret": bool(provider.client_secret),
        "auth_url": provider.auth_url,
        "token_url": provider.token_url,
        "userinfo_url": provider.userinfo_url,
        "scopes": provider.scopes,
        "id_field": provider.id_field,
        "email_field": provider.email_field,
        "name_field": provider.name_field,
        "created_at": provider.created_at,
        "updated_at": provider.updated_at,
    }


def oauth_base_url(request: Request) -> str:
    """OAuth 回调根地址。

    配置了 public_url 时以它为准（部署推荐的唯一可信来源）；否则退回
    X-Forwarded-*/Host 头推断。未配置时仍可能被伪造 Host 影响回调地址，
    但主流 OAuth 服务商会按登记值精确比对 redirect_uri，攻击收益有限。
    """
    configured = str(getattr(settings, "public_url", "") or "").strip().rstrip("/")
    if configured:
        return configured
    proto = request.headers.get("x-forwarded-proto") or request.url.scheme
    host = (
        request.headers.get("x-forwarded-host")
        or request.headers.get("host")
        or request.url.netloc
    )
    return f"{str(proto).split(',')[0].strip()}://{str(host).split(',')[0].strip()}"


def oauth_redirect_uri(request: Request) -> str:
    return f"{oauth_base_url(request)}/auth/oauth/callback"


async def create_oauth_state(
    provider: OAuthProvider, mode: str, user_id: int | None
) -> str:
    state = secrets.token_urlsafe(32)
    await OAuthState.create(
        state=state,
        provider_id=provider.id,
        mode=mode,
        user_id=user_id,
        expires_at=(await get_now()) + datetime.timedelta(minutes=15),
    )
    return state


async def take_oauth_state(state: str) -> OAuthState:
    row = await OAuthState.filter(state=state).first()
    if not row:
        raise HTTPException(400, "OAuth 状态无效或已过期")
    await row.delete()
    if _aware(row.expires_at) < await get_now():
        raise HTTPException(400, "OAuth 状态已过期，请重试")
    return row


async def create_auth_ticket(user_id: int) -> str:
    ticket = secrets.token_urlsafe(32)
    await AuthTicket.create(
        ticket_hash=hashlib.sha256(ticket.encode()).hexdigest(),
        user_id=user_id,
        expires_at=(await get_now()) + datetime.timedelta(minutes=2),
    )
    return ticket


OAUTH_REGISTRATION_CLOSED_TICKET_PREFIX = "oauth-closed."


def create_oauth_registration_closed_ticket() -> str:
    """Return a stateless ticket that only reports the closed-registration reason.

    An OAuth login that resolved to a *new* subject while the site has
    registration closed must not create an account. Returning this ticket
    keeps the one-time state flow (callback -> console exchange) intact; the
    exchange rejects it with the registration-closed message instead of
    issuing a session.
    """
    return f"{OAUTH_REGISTRATION_CLOSED_TICKET_PREFIX}{secrets.token_urlsafe(24)}"


async def consume_auth_ticket(ticket: str) -> User | None:
    if str(ticket or "").startswith(OAUTH_REGISTRATION_CLOSED_TICKET_PREFIX):
        raise HTTPException(403, "本站未开放注册")
    digest = hashlib.sha256(str(ticket or "").encode()).hexdigest()
    row = await AuthTicket.filter(ticket_hash=digest, used=False).first()
    if not row:
        raise HTTPException(400, "登录票据无效或已使用")
    now = await get_now()
    if _aware(row.expires_at) < now:
        raise HTTPException(400, "登录票据已过期")
    await AuthTicket.filter(id=row.id).update(used=True)
    if row.user_id == ADMIN_USER_ID:
        return None
    user = await User.filter(id=row.user_id).first()
    if not user or user.status != STATUS_ACTIVE:
        raise HTTPException(403, "账号不存在或已被禁用")
    return user


async def find_or_create_oauth_user(
    provider: OAuthProvider,
    subject: str,
    email: str,
    display: str,
    request: Request,
    *,
    allow_register: bool,
    link_email: str | None = None,
    intent: str = "login",
) -> tuple[User, bool]:
    """Resolve the local account behind an OAuth identity.

    Returns ``(user, created)``. Login of an already-bound identity is gated by
    ``oauth_login_enabled`` even when the caller asked to register: an existing
    binding must never become a back door around a disabled OAuth login.

    ``link_email`` is the provider-declared *verified* email (empty/None when
    the provider did not assert it); only that address may auto-link an
    existing local account.

    ``intent`` distinguishes the two entry points for *new* accounts:
    - every creation requires ``oauth_register_enabled``;
    - once an administrator has saved auth settings
      (``AUTH_POLICY_SAVED_KEY``), the master ``register_enabled`` switch is
      authoritative for every entry, including login-intent auto-registration;
    - ``register`` intent additionally comes through the explicit register
      entry, while ``login`` intent additionally requires
      ``oauth_login_enabled``. The callback re-checks the switches, so
      disabling them after start still blocks creation.

    Legacy configurations written before the master switch became binding for
    OAuth auto-registration have no ``AUTH_POLICY_SAVED_KEY``; they keep the
    previous behaviour until an administrator saves auth settings, which is
    also the only supported way to enable OAuth in the first place.
    """
    account = await OAuthAccount.filter(
        provider_id=provider.id, subject=subject
    ).first()
    if account:
        user = await User.filter(id=account.user_id).first()
        if not user or user.status != STATUS_ACTIVE:
            raise HTTPException(403, "绑定的账号不存在或已被禁用")
        if not _bool_setting("oauth_login_enabled", False):
            raise HTTPException(403, "OAuth 登录未开启")
        return user, False

    normalized_email = normalize_email(email)
    verified_email = normalize_email(link_email or "")
    if verified_email and _bool_setting("oauth_auto_link_email", True):
        user = await User.filter(email=verified_email).first()
        if user:
            if user.status != STATUS_ACTIVE:
                raise HTTPException(403, "该邮箱绑定的账号已被禁用")
            # Auto-linking signs the visitor into an existing account, so it is
            # a login path and must respect the login switch.
            if not _bool_setting("oauth_login_enabled", False):
                raise HTTPException(403, "OAuth 登录未开启")
            await OAuthAccount.create(
                provider_id=provider.id,
                subject=subject,
                user_id=user.id,
                email=verified_email,
            )
            return user, False

    # 新账号创建先要求 OAuth 注册开关；管理端保存过认证设置后，站点总注册
    # 开关对所有入口生效——登录入口也不能在关闭注册时创建账号。旧配置（升级
    # 前或直接写入配置、从未在管理端保存过认证设置）没有该标记，沿用旧行为，
    # 避免升级后既有 OAuth 部署突然无法登录；而启用 OAuth 的唯一受支持路径
    # 就是保存认证设置，因此真实站点进入可用状态时总开关必然已经生效。
    if not allow_register or not _bool_setting("oauth_register_enabled", False):
        raise HTTPException(403, "该第三方账号尚未绑定本站账号，请联系管理员或先注册后绑定")
    if _bool_setting(AUTH_POLICY_SAVED_KEY, False) and not _bool_setting(
        "register_enabled", False
    ):
        raise HTTPException(403, "本站未开放注册")
    if intent != "register" and not _bool_setting("oauth_login_enabled", False):
        raise HTTPException(403, "OAuth 登录未开启")

    # 用第三方昵称/邮箱前缀生成唯一用户名。
    base = re.sub(r"[^A-Za-z0-9_\-一-龥]", "", display or "")
    base = base[:24] or "oauth"
    if len(base) < 2:
        base = f"oauth_{base}"
    username = base
    suffix = 0
    while (
        await User.filter(username=username).exists()
        or username.lower() in RESERVED_USERNAMES
        or username.lower() == admin_username().lower()
    ):
        suffix += 1
        username = f"{base[:24]}_{suffix}"
    if normalized_email and await User.filter(email=normalized_email).exists():
        raise HTTPException(
            409, "无法使用该邮箱创建账号，请直接登录或在账户设置中绑定第三方账号"
        )

    now = await get_now()
    valid_days = _int_setting("default_user_valid_days", 30)
    ip = get_client_ip(request)
    user = await User.create(
        username=username,
        email=normalized_email or None,
        password_hash=None,
        # OAuth 新账号创建后必须先设置本站密码，才能获得完整会话。
        must_change_password=True,
        role=ROLE_USER,
        status=STATUS_ACTIVE,
        expire_at=(now + datetime.timedelta(days=valid_days)) if valid_days > 0 else None,
        register_ip=ip[:64],
        register_region=(await lookup_async(ip))[:255] or None,
        last_login_at=now,
        last_login_ip=ip[:64],
        last_login_region=(await lookup_async(ip))[:255] or None,
    )
    await OAuthAccount.create(
        provider_id=provider.id,
        subject=subject,
        user_id=user.id,
        email=normalized_email or None,
    )
    await write_log(
        "register",
        actor={"user_id": user.id, "username": user.username, "ip": ip},
        request=request,
        detail=f"OAuth 注册: {provider.name}",
    )
    return user, True


async def list_user_oauth_accounts(user_id: int) -> list[dict]:
    rows = await OAuthAccount.filter(user_id=user_id).all()
    provider_ids = {row.provider_id for row in rows}
    providers = {
        provider.id: provider
        for provider in await OAuthProvider.filter(id__in=list(provider_ids)).all()
    } if provider_ids else {}
    result = []
    for row in rows:
        provider = providers.get(row.provider_id)
        result.append(
            {
                "provider_id": row.provider_id,
                "provider_name": provider.name if provider else "未知服务商",
                "provider_slug": provider.slug if provider else "",
                "email": row.email,
                "created_at": row.created_at,
            }
        )
    return result
