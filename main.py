# @Time    : 2023/8/9 23:23
# @Author  : Lan
# @File    : main.py
# @Software: PyCharm
import asyncio
import time
from contextlib import asynccontextmanager
from urllib.parse import urlsplit

from fastapi import FastAPI
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse
from tortoise import Tortoise
from tortoise.contrib.fastapi import tortoise_exception_handlers

from apps.admin.views import admin_api
from apps.admin.account_views import admin_account_api
from apps.base.account_views import auth_api, user_api
from apps.base.accounts import SESSION_COOKIE
from apps.base.config import (
    ensure_auth_policy_marker,
    ensure_security_settings,
    ensure_settings_row,
    is_runtime_initialized,
    refresh_settings,
)
from apps.base.models import KeyValue
from apps.base.pages import not_found_handler, router as pages_router
from apps.base.setup_wizard import build_setup_page, is_setup_path, setup_response, wants_html_response
from apps.base.tasks import (
    clean_account_data,
    clean_expired_presign_sessions,
    clean_incomplete_uploads,
    delete_expire_files,
    prepare_ip2region,
)
from apps.base.views import share_api, chunk_api, presign_api
from apps.base.mcp import router as mcp_router
from core.database import db_startup_lock, init_db
from core.errors import StorageError
from core.logger import get_log_level_name, is_access_log_enabled, logger
from core.settings import settings
from core.version import APP_VERSION


@asynccontextmanager
async def lifespan(app: FastAPI):
    logger.info("正在初始化应用...")
    # 初始化数据库
    await init_db()

    # 加载配置（多进程下串行化启动写操作）
    async with db_startup_lock():
        await load_config()
    # 启动后台任务
    task = asyncio.create_task(delete_expire_files())
    chunk_cleanup_task = asyncio.create_task(clean_incomplete_uploads())
    presign_cleanup_task = asyncio.create_task(clean_expired_presign_sessions())
    account_cleanup_task = asyncio.create_task(clean_account_data())
    ip2region_task = asyncio.create_task(prepare_ip2region())
    logger.info("应用初始化完成")

    try:
        yield
    finally:
        task.cancel()
        chunk_cleanup_task.cancel()
        presign_cleanup_task.cancel()
        account_cleanup_task.cancel()
        ip2region_task.cancel()
        await asyncio.gather(
            task,
            chunk_cleanup_task,
            presign_cleanup_task,
            account_cleanup_task,
            ip2region_task,
            return_exceptions=True,
        )
        await Tortoise.close_connections()
        logger.info("应用已关闭")


async def load_config():
    await ensure_settings_row()
    await KeyValue.update_or_create(
        key="sys_start", defaults={"value": int(time.time() * 1000)}
    )
    # refresh_settings already syncs every rate limiter (error/metadata/upload/login)
    # via _sync_ip_limits; do not hand-sync a subset here — that once drifted by
    # missing the metadata limiter.
    await refresh_settings(force=True)
    await ensure_security_settings()
    # 升级迁移：旧版本已启用 OAuth 的配置补写认证策略标记，使总注册开关
    # 对旧部署的新账号创建同样生效（见 ensure_auth_policy_marker）。
    await ensure_auth_policy_marker()

    # Rate limiters keep per-process state (apps.base.dependencies.IPRateLimit).
    # With multiple workers each process counts independently, so the effective
    # threshold scales with the worker count and resets on restart.
    if settings.server_workers > 1:
        logger.warning(
            "server_workers=%s：进程内限流在多 worker 下各自独立，阈值将按 worker 数放大；"
            "如需完整限流请使用单 worker（默认）或改造为共享存储限流",
            settings.server_workers,
        )


# Tortoise 的 ORM 异常映射（DoesNotExist → 404、IntegrityError → 422）。
# 只注册处理器；连接初始化统一由 lifespan 里的 init_db() 负责，
# 避免 register_tortoise 合并 lifespan 造成的双重初始化。
app = FastAPI(
    lifespan=lifespan,
    version=APP_VERSION,
    exception_handlers=tortoise_exception_handlers(),
)


@app.exception_handler(StorageError)
async def storage_error_handler(request, exc: StorageError):
    # Render StorageError exactly like FastAPI renders HTTPException so the
    # framework-free storage layer keeps identical client-visible responses.
    return JSONResponse(status_code=exc.status_code, content={"detail": exc.detail})


UNSAFE_METHODS = {"POST", "PUT", "PATCH", "DELETE"}


@app.middleware("http")
async def cookie_csrf_middleware(request, call_next):
    """Cookie 会话的 CSRF 防线。

    SameSite=Lax 已经拦住跨站表单 POST，这里再用 Origin / Sec-Fetch-Site
    兜底。携带 Authorization 的请求不是浏览器自动附加凭证，无需检查。
    """
    if (
        request.method in UNSAFE_METHODS
        and SESSION_COOKIE in request.cookies
        and not request.headers.get("authorization")
    ):
        sec_fetch_site = request.headers.get("sec-fetch-site")
        # 浏览器自动附加、页面无法伪造：same-origin 直接放行，也避免反向
        # 代理改写了 Host 时把正常控制台请求误判成跨站。
        if sec_fetch_site == "same-origin":
            return await call_next(request)
        if sec_fetch_site == "cross-site":
            return JSONResponse(
                status_code=403, content={"detail": "跨站请求被拒绝"}
            )
        origin = request.headers.get("origin")
        if origin:
            allowed = {request.headers.get("host", "")}
            forwarded_host = request.headers.get("x-forwarded-host", "")
            if forwarded_host:
                allowed.add(forwarded_host.split(",")[0].strip())
            configured = str(getattr(settings, "public_url", "") or "")
            if configured:
                allowed.add(urlsplit(configured).netloc)
            if urlsplit(origin).netloc not in allowed:
                return JSONResponse(
                    status_code=403, content={"detail": "跨站请求被拒绝"}
                )
    return await call_next(request)


@app.middleware("http")
async def refresh_settings_middleware(request, call_next):
    await refresh_settings()
    path = request.url.path.rstrip("/") or "/"
    # /health 是存活探针：初始化前也必须返回 200，否则容器会被标成 unhealthy。
    if not is_runtime_initialized() and not is_setup_path(request.url.path) and path != "/health":
        if wants_html_response(request):
            return setup_response(build_setup_page())
        return JSONResponse(
            status_code=428,
            content={
                "code": 428,
                "message": "系统未初始化，请先完成初始化",
                "msg": "系统未初始化，请先完成初始化",
                "detail": {"setup": "/setup"},
            },
        )
    return await call_next(request)

# 控制台是本站自己的静态资源（无内联脚本），用严格 CSP 把 XSS 的利用面
# 压到最小：即便某处漏转义，也无法加载外部脚本或把数据外发。
CONSOLE_CSP = "; ".join(
    [
        "default-src 'self'",
        "script-src 'self'",
        # 控制台用 style 属性画进度条，必须允许内联样式；脚本仍然只允许同源。
        "style-src 'self' 'unsafe-inline'",
        "img-src 'self' data: blob: https:",
        "font-src 'self' data:",
        "connect-src 'self'",
        "object-src 'none'",
        "base-uri 'none'",
        "form-action 'self'",
        "frame-ancestors 'none'",
    ]
)


@app.middleware("http")
async def security_headers_middleware(request, call_next):
    response = await call_next(request)
    headers = response.headers
    headers.setdefault("X-Content-Type-Options", "nosniff")
    headers.setdefault("Referrer-Policy", "strict-origin-when-cross-origin")
    headers.setdefault(
        "Permissions-Policy", "camera=(), microphone=(), geolocation=()"
    )
    path = request.url.path
    if path == "/console" or path.startswith("/console/"):
        headers.setdefault("Content-Security-Policy", CONSOLE_CSP)
        headers.setdefault("X-Frame-Options", "DENY")
    else:
        # 主题页允许同源嵌入（保持既有行为），但禁止第三方站点套壳。
        headers.setdefault("X-Frame-Options", "SAMEORIGIN")
    return response


app.add_middleware(
    CORSMiddleware,
    allow_origins=["*"],
    # 前端使用 Bearer Token，不依赖 Cookie credentials。
    # allow_origins=["*"] 与 allow_credentials=True 组合不符合 CORS 规范。
    allow_credentials=False,
    allow_methods=["*"],
    allow_headers=["*"],
)

app.include_router(share_api)
app.include_router(chunk_api)
app.include_router(presign_api)
app.include_router(presign_api, prefix="/api")
app.include_router(admin_api)
app.include_router(admin_account_api)
app.include_router(auth_api)
app.include_router(user_api)
app.include_router(pages_router)
app.include_router(mcp_router)

# 404 时返回主题首页（index 兼任 exception handler 与 GET / 路由）
app.add_exception_handler(404, not_found_handler)


if __name__ == "__main__":
    import uvicorn

    uvicorn.run(
        app="main:app",
        host=settings.server_host,
        port=settings.server_port,
        reload=False,
        workers=settings.server_workers,
        log_level=get_log_level_name(),
        access_log=is_access_log_enabled(),
    )
