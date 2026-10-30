"""控制台会话 Cookie：HttpOnly、可独立鉴权、退出清除、跨站写操作被拒。"""

import pytest

from tests.conftest import TEST_ADMIN_PASSWORD

COOKIE = "fcb_session"


async def _login(client):
    response = await client.post(
        "/auth/login",
        json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
    )
    assert response.status_code == 200, response.text
    return response


@pytest.mark.usefixtures("initialized_client")
class TestSessionCookie:
    async def test_login_sets_httponly_samesite_cookie(self, initialized_client):
        response = await _login(initialized_client)
        set_cookie = response.headers.get("set-cookie", "")
        assert f"{COOKIE}=" in set_cookie
        assert "HttpOnly" in set_cookie
        assert "samesite=lax" in set_cookie.lower()
        assert COOKIE in initialized_client.cookies

    async def test_cookie_alone_authenticates(self, initialized_client):
        await _login(initialized_client)
        # 不发送 Authorization，只靠浏览器自动携带的 Cookie。
        me = await initialized_client.get("/auth/me")
        assert me.status_code == 200, me.text
        assert me.json()["detail"]["is_admin"] is True

    async def test_logout_clears_cookie(self, initialized_client):
        await _login(initialized_client)
        out = await initialized_client.post("/auth/logout")
        assert out.status_code == 200, out.text
        assert COOKIE not in initialized_client.cookies
        me = await initialized_client.get("/auth/me")
        assert me.status_code == 401, me.text

    async def test_cross_site_write_is_rejected(self, initialized_client):
        await _login(initialized_client)
        blocked = await initialized_client.post(
            "/auth/logout", headers={"Origin": "https://evil.example"}
        )
        assert blocked.status_code == 403, blocked.text
        # 拒绝后会话仍然有效。
        assert (await initialized_client.get("/auth/me")).status_code == 200

    async def test_sec_fetch_site_cross_site_is_rejected(self, initialized_client):
        await _login(initialized_client)
        blocked = await initialized_client.post(
            "/auth/logout", headers={"Sec-Fetch-Site": "cross-site"}
        )
        assert blocked.status_code == 403, blocked.text

    async def test_same_origin_write_is_allowed(self, initialized_client):
        await _login(initialized_client)
        allowed = await initialized_client.post(
            "/auth/logout", headers={"Origin": "http://test"}
        )
        assert allowed.status_code == 200, allowed.text

    async def test_sec_fetch_site_same_origin_wins_over_host_mismatch(
        self, initialized_client
    ):
        """反向代理改写 Host 时，浏览器的 same-origin 标记仍然可信。"""
        await _login(initialized_client)
        allowed = await initialized_client.post(
            "/auth/logout",
            headers={
                "Sec-Fetch-Site": "same-origin",
                "Origin": "https://files.example.com",
            },
        )
        assert allowed.status_code == 200, allowed.text

    async def test_configured_public_url_origin_is_allowed(
        self, initialized_client
    ):
        from apps.base.models import KeyValue
        from core.settings import settings

        record = await KeyValue.filter(key="settings").first()
        config = dict(record.value or {})
        config["public_url"] = "https://files.example.com"
        record.value = config
        await record.save()
        settings.user_config = config

        await _login(initialized_client)
        allowed = await initialized_client.post(
            "/auth/logout", headers={"Origin": "https://files.example.com"}
        )
        assert allowed.status_code == 200, allowed.text

    async def test_bearer_requests_are_not_csrf_checked(self, initialized_client):
        login = await _login(initialized_client)
        token = login.json()["detail"]["token"]
        out = await initialized_client.post(
            "/auth/logout",
            headers={
                "Origin": "https://evil.example",
                "Authorization": f"Bearer {token}",
            },
        )
        # Bearer 由客户端显式携带，跨站页面无法自动附加，不适用 CSRF 检查。
        assert out.status_code == 200, out.text
