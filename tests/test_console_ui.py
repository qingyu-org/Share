"""控制台 UI 路由、菜单、无障碍与鉴权的回归锁定。"""

from pathlib import Path

import pytest

from tests.conftest import TEST_ADMIN_PASSWORD

ROOT = Path(__file__).resolve().parent.parent


def _console_js() -> str:
    return (ROOT / "console" / "app.js").read_text(encoding="utf-8")


def _console_css() -> str:
    return (ROOT / "console" / "app.css").read_text(encoding="utf-8")


def test_console_routes_cover_guards_and_canonical_not_found():
    js = _console_js()
    assert "const AUTH_PAGE_PATHS = ['login', 'register', 'forgot', 'email-login', 'oauth', 'setup-password'];" in js
    assert "skipAuthRedirect: true" in js
    assert "function redirectToLogin" in js
    assert "state.me.user && state.me.user.must_change_password" in js
    assert "error.code === 'PASSWORD_SETUP_REQUIRED'" in js
    assert "function consumeNextRoute" in js
    assert "navigate(consumeNextRoute(state.me))" in js
    assert "function renderNotFound" in js
    assert "if (mode === 'admin' && !state.me.is_admin)" in js
    assert "当前账号没有管理员权限" in js
    # 初始空白 hash 不应直接渲染过期会话提示。
    assert "if (!rawHash || rawHash === '#' || rawHash === '#/')" in js


def test_console_has_grouped_menus_and_local_files_page():
    js = _console_js()
    assert "['local', '本地文件', 'drive']" in js
    assert "'admin/local': ['本地文件'" in js
    assert "function adminLocalFilesHtml" in js
    assert "/admin/local/lists" in js
    assert "/admin/local/share" in js
    assert "/admin/local/delete" in js
    assert 'data-form="local-share-form"' in js
    assert "aria-current=\"page\"" in js
    assert "aria-expanded" in js
    assert "设置分区" in js


def test_console_accessibility_and_theme_polish():
    js = _console_js()
    css = _console_css()
    assert 'aria-label="关闭弹窗"' in js
    assert "aria-labelledby=\"modal-title\"" in js
    assert "aria-label=\"${e(label)}\"" in js
    assert "scroll-to" in js
    assert ".stat-label {" in css
    assert ".stat-value {" in css
    assert ".upload-drop {" in css
    assert ".section-nav {" in css
    assert ".settings-actions {" in css
    assert ":focus-visible" in css
    assert "prefers-reduced-motion: reduce" in css
    assert ".badge.success { color: #6ee7b7; }" in css


def test_setup_pages_support_dark_mode():
    from apps.base.setup_wizard import build_setup_page, build_setup_success_page

    assert "prefers-color-scheme: dark" in build_setup_page()
    assert "prefers-color-scheme: dark" in build_setup_success_page()


@pytest.mark.asyncio
async def test_console_admin_and_user_routes_require_authentication(initialized_client):
    client = initialized_client

    admin_login = await client.post(
        "/auth/login",
        json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
    )
    assert admin_login.status_code == 200, admin_login.text
    admin_token = admin_login.json()["detail"]["token"]
    admin_headers = {"Authorization": f"Bearer {admin_token}"}

    created = await client.post(
        "/admin/users",
        json={
            "username": "ui-viewer",
            "email": "ui-viewer@example.com",
            "password": "alice-password",
            "expire_days": 30,
        },
        headers=admin_headers,
    )
    assert created.status_code == 200, created.text

    user_login = await client.post(
        "/auth/login",
        json={"account": "ui-viewer", "password": "alice-password"},
    )
    assert user_login.status_code == 200, user_login.text
    user_headers = {
        "Authorization": f"Bearer {user_login.json()['detail']['token']}"
    }
    # 登录响应会写入会话 Cookie；后续匿名请求必须显式清除，避免共用测试
    # 客户端的 Cookie 罐把未登录场景变成已登录。
    client.cookies.clear()

    admin_requests = [
        ("get", "/admin/console/overview", {}),
        ("get", "/admin/local/lists", {"params": {"path": ""}}),
        (
            "post",
            "/admin/local/share",
            {"json": {"filename": "x.txt", "expire_value": 1, "expire_style": "day"}},
        ),
        ("delete", "/admin/local/delete", {"json": {"filename": "x.txt"}}),
        ("get", "/admin/users", {}),
    ]
    for method, path, kwargs in admin_requests:
        anonymous = await client.request(method, path, **kwargs)
        assert anonymous.status_code == 401, (method, path, anonymous.text)
        as_user = await client.request(method, path, headers=user_headers, **kwargs)
        assert as_user.status_code in {401, 403}, (method, path, as_user.text)

    for path in ("/user/overview", "/user/files", "/user/oauth-accounts"):
        anonymous = await client.get(path)
        assert anonymous.status_code == 401, (path, anonymous.text)
