"""登录、注册、用户中心与 OAuth2 路由。"""
from __future__ import annotations

import datetime
import hmac
import urllib.parse
from typing import Any

import aiohttp
from fastapi import APIRouter, Depends, HTTPException, Query, Request, Response
from fastapi.responses import RedirectResponse
from pydantic import BaseModel
from tortoise.expressions import Q

from apps.base.accounts import (
    ADMIN_USER_ID,
    ROLE_ADMIN,
    consume_auth_ticket,
    create_and_send_email_code,
    create_auth_ticket,
    create_oauth_registration_closed_ticket,
    create_oauth_state,
    create_user_token,
    find_or_create_oauth_user,
    get_usage_snapshot,
    is_user_expired,
    list_user_oauth_accounts,
    clear_session_cookie,
    request_is_https,
    set_session_cookie,
    user_session_expire_seconds,
    login_with_email_code,
    login_with_password,
    oauth_redirect_uri,
    password_setup_error,
    password_setup_required,
    register_user,
    renew_user,
    required_actor,
    resolve_actor,
    serialize_user,
    take_oauth_state,
    verify_email_code,
    write_log,
)
from apps.base.models import (
    AccessLog,
    FileCodes,
    OAuthAccount,
    OAuthProvider,
    User,
)
from apps.base.mailer import smtp_configured
from apps.base.quota import owned_storage_queryset
from apps.base.services import (
    delete_stored_object,
    is_upload_placeholder,
    stored_file_of,
)
from apps.base.local_share import should_skip_storage_delete
from core.response import APIResponse
from core.settings import settings
from core.storage import storages
from core.utils import get_now, hash_password
from apps.base.utils import ip_limit
from core.logger import logger

auth_api = APIRouter(prefix="/auth", tags=["认证"])
user_api = APIRouter(prefix="/user", tags=["用户中心"])


# ============================================================================
# 请求模型
# ============================================================================


class LoginRequest(BaseModel):
    account: str = ""
    username: str = ""
    password: str = ""


class RegisterRequest(BaseModel):
    username: str
    email: str
    password: str
    code: str = ""


class EmailCodeRequest(BaseModel):
    email: str
    purpose: str = "register"


class EmailLoginRequest(BaseModel):
    email: str
    code: str


class ResetPasswordRequest(BaseModel):
    email: str
    code: str
    new_password: str


class PasswordChangeRequest(BaseModel):
    current_password: str = ""
    new_password: str


class OAuthExchangeRequest(BaseModel):
    ticket: str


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


def _public_user(actor: dict) -> dict[str, Any]:
    user: User | None = actor.get("user")
    if user is None:
        from apps.base.accounts import admin_public_account

        return admin_public_account()
    return serialize_user(user)


def _page(page: int, size: int) -> tuple[int, int]:
    return max(1, page), min(max(1, size), 100)


def _file_item(file_code: FileCodes) -> dict[str, Any]:
    name = f"{file_code.prefix}{file_code.suffix}" or (file_code.uuid_file_name or "未命名")
    expired_at = file_code.expired_at
    if expired_at is not None and expired_at.tzinfo is None:
        expired_at = expired_at.replace(
            tzinfo=datetime.timezone(datetime.timedelta(hours=8))
        )
    current = datetime.datetime.now(datetime.timezone(datetime.timedelta(hours=8)))
    is_expired = file_code.expired_count == 0 or (
        expired_at is not None and file_code.expired_count < 0 and expired_at < current
    )
    return {
        "id": file_code.id,
        "code": file_code.code,
        "name": name,
        "size": file_code.size or 0,
        "is_text": file_code.text is not None,
        "is_chunked": file_code.is_chunked,
        "expired_at": file_code.expired_at,
        "expired_count": file_code.expired_count,
        "used_count": file_code.used_count,
        "created_at": file_code.created_at,
        "is_expired": is_expired,
    }


# ============================================================================
# 公开配置 / 登录 / 注册
# ============================================================================


@auth_api.get("/config")
async def auth_public_config():
    providers = await OAuthProvider.filter(enabled=True).order_by("id").all()
    return APIResponse(
        detail={
            "site": {
                "name": settings.name,
                "description": settings.description,
                "icon": getattr(settings, "site_icon", "") or "",
            },
            "auth": {
                "register_enabled": _bool_setting("register_enabled"),
                "password_login_enabled": _bool_setting("password_login_enabled", True),
                "email_login_enabled": _bool_setting("email_login_enabled", True),
                "email_code_login_enabled": _bool_setting("email_code_login_enabled"),
                "email_register_verify": _bool_setting("email_register_verify", True),
                "email_register_available": _bool_setting(
                    "email_register_verify", True
                )
                and smtp_configured(),
                "oauth_login_enabled": _bool_setting("oauth_login_enabled"),
                "oauth_register_enabled": _bool_setting("oauth_register_enabled"),
                "smtp_configured": smtp_configured(),
                "upload_require_login": not _bool_setting("open_upload", True),
                "download_require_login": _bool_setting("download_require_login"),
                "password_min_length": max(6, _int_setting("password_min_length", 8)),
                "default_user_valid_days": _int_setting("default_user_valid_days", 30),
                "self_renew_enabled": _bool_setting("self_renew_enabled", True),
                "renew_days": _int_setting("renew_days", 30),
                "max_user_valid_days": _int_setting("max_user_valid_days", 365),
            },
            "oauth_providers": [
                {"slug": provider.slug, "name": provider.name} for provider in providers
            ],
        }
    )


@auth_api.post("/login")
async def login(data: LoginRequest, request: Request, response: Response):
    # 只把失败的登录计入窗口：正常登录不应消耗重试额度。
    ip = ip_limit["login"](request)
    account = data.account or data.username
    try:
        result = await login_with_password(account, data.password, request)
    except HTTPException as exc:
        if exc.status_code in {400, 401, 403}:
            ip_limit["login"].add_ip(ip)
        raise
    set_session_cookie(
        response,
        request,
        result["token"],
        result.get("expires_in") or user_session_expire_seconds(),
    )
    return APIResponse(detail=result)


@auth_api.post("/register")
async def register(data: RegisterRequest, request: Request, response: Response):
    ip_limit["register"].hit(request)
    result = await register_user(
        username=data.username,
        email=data.email,
        password=data.password,
        code=data.code,
        request=request,
    )
    set_session_cookie(
        response,
        request,
        result["token"],
        result.get("expires_in") or user_session_expire_seconds(),
    )
    return APIResponse(detail=result)


@auth_api.post("/email-code")
async def send_email_code(data: EmailCodeRequest, request: Request):
    ip_limit["email_code"].hit(request)
    # 重置密码场景不暴露邮箱是否注册：统一返回成功，但只有已注册邮箱才真正发送。
    if data.purpose == "reset":
        email = str(data.email or "").strip().lower()
        user = await User.filter(email=email).first()
        if not user:
            return APIResponse(detail={"ok": True, "expires_in": 600, "cooldown": 60})
    result = await create_and_send_email_code(data.email, data.purpose, request)
    return APIResponse(detail=result)


@auth_api.post("/email-login")
async def email_login(data: EmailLoginRequest, request: Request, response: Response):
    ip = ip_limit["login"](request)
    try:
        result = await login_with_email_code(data.email, data.code, request)
    except HTTPException as exc:
        if exc.status_code in {400, 401, 403, 404}:
            ip_limit["login"].add_ip(ip)
        raise
    set_session_cookie(
        response,
        request,
        result["token"],
        result.get("expires_in") or user_session_expire_seconds(),
    )
    return APIResponse(detail=result)


@auth_api.post("/reset-password")
async def reset_password(
    data: ResetPasswordRequest, request: Request, response: Response
):
    ip_limit["password_reset"].hit(request)
    from apps.base.accounts import validate_password

    new_password = validate_password(data.new_password)
    await verify_email_code(data.email, data.code, "reset")
    user = await User.filter(email=str(data.email or "").strip().lower()).first()
    if not user:
        raise HTTPException(404, "该邮箱尚未注册")
    await User.filter(id=user.id).update(
        password_hash=hash_password(new_password),
        token_version=(user.token_version or 0) + 1,
        must_change_password=False,
    )
    user = await User.get(id=user.id)
    token = create_user_token(user)
    expires_in = user_session_expire_seconds()
    set_session_cookie(response, request, token, expires_in)
    await write_log(
        "password_reset",
        actor={"user_id": user.id, "username": user.username},
        detail="通过邮箱验证码重置密码",
    )
    return APIResponse(
        detail={"token": token, "user": serialize_user(user), "is_admin": False}
    )


@auth_api.get("/me")
async def auth_me(actor: dict = Depends(required_actor)):
    from apps.base.accounts import admin_public_account

    user = actor.get("user")
    return APIResponse(
        detail={
            "user": serialize_user(user) if user else admin_public_account(),
            "is_admin": bool(actor.get("is_admin")),
            "is_guest": False,
        }
    )


@auth_api.post("/logout")
async def logout(request: Request, response: Response):
    # 清除浏览器会话 Cookie；JWT 本身无状态，需要让其它设备也失效时由
    # 管理员强制下线或修改密码（自增 token_version）。
    clear_session_cookie(response)
    return APIResponse(detail={"ok": True})


@auth_api.post("/password")
async def change_password(
    data: PasswordChangeRequest,
    request: Request,
    response: Response,
    actor: dict = Depends(required_actor),
):
    from apps.base.accounts import admin_change_password, change_user_password
    from apps.base.auth import get_admin_session_expire_seconds

    # 改密接口同样校验当前密码，错误次数并入登录限流，防止被盗会话暴力
    # 猜测当前密码。
    ip = ip_limit["login"](request)
    try:
        if actor.get("is_admin") and actor.get("user") is None:
            result = await admin_change_password(
                data.current_password, data.new_password
            )
            expires_in = get_admin_session_expire_seconds()
        else:
            user = actor["user"]
            result = await change_user_password(
                user, data.current_password, data.new_password
            )
            result = {**result, "is_admin": user.role == ROLE_ADMIN}
            expires_in = user_session_expire_seconds()
    except HTTPException as exc:
        if exc.status_code == 400 and str(exc.detail) == "当前密码不正确":
            ip_limit["login"].add_ip(ip)
        raise
    if result.get("token"):
        set_session_cookie(response, request, result["token"], expires_in)
    return APIResponse(detail=result)


# ============================================================================
# OAuth2
# ============================================================================


OAUTH_STATE_COOKIE = "fcb_oauth_state"


def _console_redirect(params: dict[str, str], path: str = "login") -> RedirectResponse:
    query = urllib.parse.urlencode({k: v for k, v in params.items() if v})
    suffix = f"?{query}" if query else ""
    response = RedirectResponse(url=f"/console/#/{path}{suffix}", status_code=303)
    # 无论成功失败都清理一次性状态 Cookie。
    response.delete_cookie(OAUTH_STATE_COOKIE, path="/auth/oauth")
    return response


@auth_api.get("/oauth/{slug}/start")
async def oauth_start(slug: str, request: Request, mode: str = "login"):
    ip_limit["oauth"].hit(request)
    actor = await resolve_actor(request)
    if mode not in {"login", "register", "bind"}:
        raise HTTPException(400, "OAuth 模式不正确")
    # 受限会话（OAuth 新账号尚未设密）只能访问 /auth/me、/auth/password、
    # /auth/logout，不能发起登录/注册/绑定流程。
    if actor and password_setup_required(actor):
        raise password_setup_error()
    if mode == "bind":
        if not actor:
            raise HTTPException(401, "请先登录后再绑定第三方账号")
        if actor.get("is_admin") and actor.get("user") is None:
            raise HTTPException(400, "管理员账号不支持绑定第三方登录")
    if mode == "login" and not _bool_setting("oauth_login_enabled"):
        raise HTTPException(403, "OAuth 登录未开启")
    if mode == "register":
        if not _bool_setting("register_enabled"):
            raise HTTPException(403, "本站未开放注册")
        if not _bool_setting("oauth_register_enabled"):
            raise HTTPException(403, "OAuth 注册未开启")

    provider = await OAuthProvider.filter(slug=slug).first()
    if not provider or not provider.enabled:
        raise HTTPException(404, "OAuth 服务商不存在或已停用")
    if not provider.client_id or not provider.client_secret:
        raise HTTPException(400, "OAuth 服务商未配置 Client ID/Secret")
    if not provider.auth_url or not provider.token_url or not provider.userinfo_url:
        raise HTTPException(400, "OAuth 服务商端点配置不完整")

    state = await create_oauth_state(
        provider, mode, actor.get("id") if actor else None
    )
    params = {
        "response_type": "code",
        "client_id": provider.client_id,
        "redirect_uri": oauth_redirect_uri(request),
        "scope": provider.scopes or "openid profile email",
        "state": state,
    }
    separator = "&" if "?" in provider.auth_url else "?"
    response = RedirectResponse(
        url=f"{provider.auth_url}{separator}{urllib.parse.urlencode(params)}",
        status_code=302,
    )
    # 将 state 绑定到当前浏览器，防止 OAuth 登录 CSRF（攻击者诱导受害者
    # 完成自己发起的授权回调，从而把受害者登录到攻击者账号）。
    response.set_cookie(
        OAUTH_STATE_COOKIE,
        state,
        max_age=900,
        httponly=True,
        samesite="lax",
        secure=request_is_https(request),
        path="/auth/oauth",
    )
    return response


def _pick_path(data: dict, path: str) -> str:
    current: Any = data
    for part in str(path or "").split("."):
        if not part:
            continue
        if not isinstance(current, dict):
            return ""
        current = current.get(part)
    if current is None:
        return ""
    return str(current)


async def _exchange_token(
    provider: OAuthProvider, code: str, redirect_uri: str
) -> dict[str, Any]:
    payload = {
        "grant_type": "authorization_code",
        "code": code,
        "redirect_uri": redirect_uri,
        "client_id": provider.client_id,
        "client_secret": provider.client_secret,
    }
    timeout = aiohttp.ClientTimeout(total=20)
    async with aiohttp.ClientSession(timeout=timeout) as session:
        async with session.post(
            provider.token_url,
            data=payload,
            headers={"Accept": "application/json"},
        ) as response:
            raw = await response.text()
            if response.status != 200:
                raise HTTPException(502, f"OAuth 换取令牌失败: HTTP {response.status}")
            content_type = response.headers.get("content-type", "")
            if "application/json" in content_type:
                import json

                try:
                    return json.loads(raw)
                except ValueError:
                    raise HTTPException(502, "OAuth 令牌响应不是合法 JSON")
            return dict(urllib.parse.parse_qsl(raw))


async def _fetch_userinfo(provider: OAuthProvider, access_token: str) -> dict:
    timeout = aiohttp.ClientTimeout(total=20)
    async with aiohttp.ClientSession(timeout=timeout) as session:
        async with session.get(
            provider.userinfo_url,
            headers={
                "Authorization": f"Bearer {access_token}",
                "Accept": "application/json",
                "User-Agent": "FileCodeBox",
            },
        ) as response:
            if response.status != 200:
                raise HTTPException(502, f"OAuth 获取用户信息失败: HTTP {response.status}")
            raw = await response.content.read(1024 * 1024)
            import json

            try:
                data = json.loads(raw)
            except ValueError:
                raise HTTPException(502, "OAuth 用户信息不是合法 JSON")
            if not isinstance(data, dict):
                raise HTTPException(502, "OAuth 用户信息格式不正确")
            return data


@auth_api.get("/oauth/callback")
async def oauth_callback(request: Request, code: str = "", state: str = ""):
    if not code or not state:
        return _console_redirect({"oauth_error": "OAuth 回调缺少参数"})
    cookie_state = request.cookies.get(OAUTH_STATE_COOKIE) or ""
    if not cookie_state or not hmac.compare_digest(cookie_state, state):
        return _console_redirect({"oauth_error": "OAuth 状态校验失败，请重新发起登录"})
    try:
        state_row = await take_oauth_state(state)
        provider = await OAuthProvider.filter(id=state_row.provider_id).first()
        if not provider or not provider.enabled:
            raise HTTPException(404, "OAuth 服务商不存在或已停用")
        token_data = await _exchange_token(
            provider, code, oauth_redirect_uri(request)
        )
        access_token = str(token_data.get("access_token") or "")
        if not access_token:
            raise HTTPException(502, "OAuth 未返回 access_token")
        info = await _fetch_userinfo(provider, access_token)
        subject = _pick_path(info, provider.id_field) or _pick_path(info, "id") or _pick_path(info, "sub")
        email = _pick_path(info, provider.email_field) or _pick_path(info, "email")
        # 只有 provider 明确声明已验证的邮箱才可用于自动关联已有账号，
        # 避免未验证邮箱造成账号接管；邮箱本身仍随绑定记录保存。
        email_verified = info.get("email_verified") is True
        link_email = email if email_verified else ""
        name = (
            _pick_path(info, provider.name_field)
            or _pick_path(info, "preferred_username")
            or _pick_path(info, "login")
            or _pick_path(info, "name")
        )
        if not subject:
            raise HTTPException(502, "OAuth 服务商未返回用户唯一标识")

        if state_row.mode == "bind":
            # 绑定是“当前已登录用户”的主动行为：回调时再次确认会话仍属于
            # 发起授权的账号，避免 state 被挪用到另一个浏览器会话。
            bind_actor = await resolve_actor(request)
            if bind_actor and password_setup_required(bind_actor):
                raise password_setup_error()
            bind_uid = bind_actor.get("user_id") if bind_actor else None
            if bind_uid is None or int(bind_uid) != int(state_row.user_id):
                raise HTTPException(401, "请先登录后再绑定第三方账号")
            user = await User.filter(id=state_row.user_id).first()
            if not user:
                raise HTTPException(404, "待绑定账号不存在")
            existing = await OAuthAccount.filter(
                provider_id=provider.id, subject=subject
            ).first()
            if existing and existing.user_id != user.id:
                raise HTTPException(409, "该第三方账号已绑定其他用户")
            if not existing:
                await OAuthAccount.create(
                    provider_id=provider.id,
                    subject=subject,
                    user_id=user.id,
                    email=email or None,
                )
            await write_log(
                "oauth_bind",
                actor={"user_id": user.id, "username": user.username},
                detail=provider.name,
            )
            ticket = await create_auth_ticket(user.id)
            return _console_redirect(
                {"ticket": ticket, "bound": "1"}, "oauth"
            )

        if state_row.mode == "register" and not _bool_setting("register_enabled"):
            raise HTTPException(403, "本站未开放注册")
        user, _created = await find_or_create_oauth_user(
            provider,
            subject,
            email,
            name or email.split("@")[0] if email else name,
            request,
            allow_register=True,
            link_email=link_email,
            intent=state_row.mode,
        )
        await write_log(
            "login",
            actor={"user_id": user.id, "username": user.username},
            request=request,
            detail=f"OAuth 登录: {provider.name}",
        )
        ticket = await create_auth_ticket(user.id)
        return _console_redirect({"ticket": ticket}, "oauth")
    except HTTPException as exc:
        if isinstance(exc.detail, str) and exc.detail == "本站未开放注册":
            # 不创建账号，但保持一次性 state 流程以 ticket 形式回到控制台；
            # exchange 会明确返回“未开放注册”，不会签发会话。
            return _console_redirect(
                {"ticket": create_oauth_registration_closed_ticket()}, "oauth"
            )
        if isinstance(exc.detail, str):
            detail = exc.detail
        elif isinstance(exc.detail, dict):
            # 受限会话等门控返回 {"code", "message"}，把可操作信息带到登录页。
            detail = str(exc.detail.get("message") or "OAuth 登录失败")
        else:
            detail = "OAuth 登录失败"
        return _console_redirect({"oauth_error": detail})


@auth_api.post("/oauth/exchange")
async def oauth_exchange(
    data: OAuthExchangeRequest, request: Request, response: Response
):
    ip_limit["oauth"].hit(request)
    user = await consume_auth_ticket(data.ticket)
    if user is None:
        from apps.base.accounts import admin_public_account, create_admin_token
        from apps.base.auth import get_admin_session_expire_seconds

        token = create_admin_token()
        set_session_cookie(
            response, request, token, get_admin_session_expire_seconds()
        )
        return APIResponse(
            detail={"token": token, "user": admin_public_account(), "is_admin": True}
        )
    token = create_user_token(user)
    set_session_cookie(response, request, token, user_session_expire_seconds())
    return APIResponse(
        detail={"token": token, "user": serialize_user(user), "is_admin": user.role == ROLE_ADMIN}
    )


# ============================================================================
# 用户中心
# ============================================================================


@user_api.get("/overview")
async def user_overview(actor: dict = Depends(required_actor)):
    user: User | None = actor.get("user")
    user_id = ADMIN_USER_ID if user is None else user.id
    usage = await get_usage_snapshot(user_id)
    quota = owned_storage_queryset(FileCodes.filter(owner_id=user_id))
    held_rows = await quota.all()
    held_size = sum(int(row.size or 0) for row in held_rows)
    recent_uploads = (
        await AccessLog.filter(kind="upload", user_id=user_id)
        .order_by("-created_at")
        .limit(6)
    )
    recent_downloads = (
        await AccessLog.filter(kind="download", user_id=user_id)
        .order_by("-created_at")
        .limit(6)
    )
    account = _public_user(actor)
    return APIResponse(
        detail={
            "user": account,
            "is_admin": bool(actor.get("is_admin")),
            "usage": usage,
            "held_files": {
                "count": len(held_rows),
                "size": held_size,
                "downloads": sum(int(row.used_count or 0) for row in held_rows),
            },
            "expiry": {
                "expire_at": user.expire_at if user else None,
                "is_expired": is_user_expired(user) if user else False,
                "self_renew_enabled": _bool_setting("self_renew_enabled", True)
                and user is not None,
                "renew_days": _int_setting("renew_days", 30),
                "max_user_valid_days": _int_setting("max_user_valid_days", 365),
            },
            "recent_uploads": [await _log_item(row) for row in recent_uploads],
            "recent_downloads": [await _log_item(row) for row in recent_downloads],
        }
    )


async def _log_item(row: AccessLog) -> dict[str, Any]:
    return {
        "id": row.id,
        "kind": row.kind,
        "file_code": row.file_code,
        "file_name": row.file_name,
        "file_size": row.file_size,
        "file_type": row.file_type,
        "ip": row.ip,
        "region": row.region,
        "status": row.status,
        "detail": row.detail,
        "created_at": row.created_at,
    }


@user_api.get("/files")
async def list_my_files(
    page: int = Query(1),
    size: int = Query(20),
    keyword: str = "",
    status: str = "",
    actor: dict = Depends(required_actor),
):
    page, size = _page(page, size)
    user: User | None = actor.get("user")
    user_id = ADMIN_USER_ID if user is None else user.id
    now = await get_now()
    # 上传落盘期间的占位记录对用户不可见，避免被当成已过期分享展示/删除。
    query = FileCodes.filter(owner_id=user_id).exclude(
        Q(expired_count=0, expired_at__gt=now)
    )
    keyword = keyword.strip()
    if keyword:
        query = query.filter(
            Q(code__icontains=keyword)
            | Q(prefix__icontains=keyword)
            | Q(suffix__icontains=keyword)
        )
    if status == "expired":
        query = query.filter(
            Q(expired_count=0) | Q(expired_at__lte=now, expired_count__lt=0)
        )
    elif status == "active":
        # 永久分享（expired_at IS NULL）也必须算作有效；直接用 NOT(...) 会因
        # SQL 的三值逻辑把 NULL 行一起排除。
        query = query.filter(
            Q(expired_count__gt=0)
            | Q(expired_count__lt=0, expired_at__isnull=True)
            | Q(expired_count__lt=0, expired_at__gt=now)
        )
    total = await query.count()
    rows = await query.order_by("-created_at").offset((page - 1) * size).limit(size)
    return APIResponse(
        detail={
            "page": page,
            "size": size,
            "total": total,
            "data": [_file_item(row) for row in rows],
        }
    )


@user_api.delete("/files/{file_id}")
async def delete_my_file(file_id: int, actor: dict = Depends(required_actor)):
    user: User | None = actor.get("user")
    user_id = ADMIN_USER_ID if user is None else user.id
    file_code = await FileCodes.filter(id=file_id, owner_id=user_id).first()
    if not file_code:
        raise HTTPException(404, "文件不存在或无权删除")
    if is_upload_placeholder(file_code, await get_now()):
        raise HTTPException(409, "文件正在上传中，暂时无法删除")
    if not should_skip_storage_delete(file_code):
        try:
            await delete_stored_object(
                storages[settings.file_storage](), stored_file_of(file_code)
            )
        except Exception:
            logger.warning(
                "用户删除分享时存储删除失败 file_id=%s", file_id, exc_info=True
            )
            raise HTTPException(503, "存储文件删除失败，请稍后重试")
    await file_code.delete()
    await write_log(
        "file_delete",
        actor=actor,
        file_code=file_code.code,
        file_name=f"{file_code.prefix}{file_code.suffix}",
        file_size=int(file_code.size or 0),
        detail="用户删除自己的分享",
    )
    return APIResponse(detail={"ok": True})


@user_api.get("/records")
async def user_records(
    page: int = Query(1),
    size: int = Query(20),
    kind: str = "",
    actor: dict = Depends(required_actor),
):
    page, size = _page(page, size)
    user: User | None = actor.get("user")
    user_id = ADMIN_USER_ID if user is None else user.id
    query = AccessLog.filter(user_id=user_id)
    if kind in {"upload", "download", "login", "register", "renew"}:
        query = query.filter(kind=kind)
    total = await query.count()
    rows = await query.order_by("-created_at").offset((page - 1) * size).limit(size)
    return APIResponse(
        detail={
            "page": page,
            "size": size,
            "total": total,
            "data": [await _log_item(row) for row in rows],
        }
    )


@user_api.post("/renew")
async def self_renew(actor: dict = Depends(required_actor)):
    user: User | None = actor.get("user")
    if user is None:
        raise HTTPException(400, "管理员账号无需续期")
    result = await renew_user(user)
    return APIResponse(detail=result)


@user_api.get("/oauth-accounts")
async def my_oauth_accounts(actor: dict = Depends(required_actor)):
    user: User | None = actor.get("user")
    if user is None:
        return APIResponse(detail={"data": []})
    return APIResponse(detail={"data": await list_user_oauth_accounts(user.id)})


@user_api.delete("/oauth-accounts/{provider_id}")
async def unbind_oauth(provider_id: int, actor: dict = Depends(required_actor)):
    user: User | None = actor.get("user")
    if user is None:
        raise HTTPException(400, "管理员账号不支持解绑")
    accounts = await OAuthAccount.filter(user_id=user.id).all()
    target = next((item for item in accounts if item.provider_id == provider_id), None)
    if not target:
        raise HTTPException(404, "未绑定该服务商")
    if not user.password_hash and len(accounts) <= 1:
        raise HTTPException(400, "这是账号最后一种登录方式，请先设置密码")
    await target.delete()
    return APIResponse(detail={"ok": True})
