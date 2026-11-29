"""Characterization tests for login/register/OAuth/SMTP policy switches.

Pins today's server-side gates and error responses so the planned refactor
does not silently change who can log in, register, bind or receive mail.
"""

import hashlib
import urllib.parse

import pytest

import apps.base.account_views as account_views
from apps.base.models import AuthTicket, KeyValue, OAuthAccount, OAuthProvider, User
from core.settings import settings
from core.utils import get_now
from tests.conftest import TEST_ADMIN_PASSWORD

USER_PASSWORD = "alice-test-password"
PROVIDER = {
    "slug": "test-sso",
    "name": "Test SSO",
    "enabled": True,
    "client_id": "client",
    "client_secret": "test-client-secret",
    "auth_url": "https://sso.example.com/authorize",
    "token_url": "https://sso.example.com/token",
    "userinfo_url": "https://sso.example.com/userinfo",
}


async def _set_db_config(key: str, value):
    record = await KeyValue.filter(key="settings").first()
    config = dict(record.value or {})
    config[key] = value
    record.value = config
    await record.save()
    settings.user_config = config


def _auth(token: str) -> dict:
    return {"Authorization": f"Bearer {token}"}


async def _admin_token(client) -> str:
    response = await client.post(
        "/auth/login",
        json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
    )
    assert response.status_code == 200, response.text
    return response.json()["detail"]["token"]


async def _create_user(client, token, **overrides) -> dict:
    payload = {
        "username": "alice",
        "email": "alice@example.com",
        "password": USER_PASSWORD,
        "expire_days": 30,
        **overrides,
    }
    response = await client.post("/admin/users", json=payload, headers=_auth(token))
    assert response.status_code == 200, response.text
    return response.json()["detail"]["user"]


async def _provider(**overrides) -> OAuthProvider:
    payload = {**PROVIDER, **overrides}
    return await OAuthProvider.create(**payload)


async def _begin_oauth(client, monkeypatch, userinfo: dict, slug: str = "test-sso") -> str:
    start = await client.get(
        f"/auth/oauth/{slug}/start", follow_redirects=False
    )
    assert start.status_code == 302, start.text
    state = urllib.parse.parse_qs(
        urllib.parse.urlparse(start.headers["location"]).query
    )["state"][0]

    async def fake_exchange(provider, code, redirect_uri):
        return {"access_token": "access-token"}

    async def fake_userinfo(provider, access_token):
        return userinfo

    monkeypatch.setattr(account_views, "_exchange_token", fake_exchange)
    monkeypatch.setattr(account_views, "_fetch_userinfo", fake_userinfo)
    return state


async def _callback(client, state: str):
    return await client.get(
        "/auth/oauth/callback",
        params={"code": "auth-code", "state": state},
        follow_redirects=False,
    )


def _redirect_params(response) -> dict[str, str]:
    location = response.headers["location"]
    if "?" not in location:
        return {}
    return {
        key: values[0]
        for key, values in urllib.parse.parse_qs(
            location.split("?", 1)[1]
        ).items()
    }


@pytest.mark.usefixtures("initialized_client")
class TestSmtpDependency:
    async def test_public_config_hides_email_registration_without_smtp(
        self, initialized_client
    ):
        detail = (await initialized_client.get("/auth/config")).json()["detail"]
        assert detail["auth"]["smtp_configured"] is False
        assert detail["auth"]["email_register_available"] is False
        assert detail["oauth_providers"] == []

    async def test_email_code_endpoints_require_smtp(self, initialized_client):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin)

        for purpose in ("register", "login", "reset"):
            response = await initialized_client.post(
                "/auth/email-code",
                json={"email": "alice@example.com", "purpose": purpose},
            )
            assert response.status_code == 503, response.text
            assert "SMTP" in response.json()["detail"]

    async def test_email_registration_is_refused_without_smtp(
        self, initialized_client
    ):
        await _set_db_config("register_enabled", 1)
        response = await initialized_client.post(
            "/auth/register",
            json={
                "username": "newbie",
                "email": "new@example.com",
                "password": USER_PASSWORD,
                "code": "123456",
            },
        )
        assert response.status_code == 403, response.text
        assert "邮箱注册未启用" in response.json()["detail"]

    async def test_email_registration_reaches_code_check_when_smtp_is_configured(
        self, initialized_client
    ):
        await _set_db_config("smtp_enabled", 1)
        await _set_db_config("smtp_host", "smtp.example.com")
        await _set_db_config("smtp_from", "noreply@example.com")
        await _set_db_config("register_enabled", 1)

        response = await initialized_client.post(
            "/auth/register",
            json={
                "username": "newbie",
                "email": "new@example.com",
                "password": USER_PASSWORD,
                "code": "000000",
            },
        )
        assert response.status_code == 400, response.text
        assert "验证码" in response.json()["detail"]

    async def test_registration_disabled_returns_403(self, initialized_client):
        response = await initialized_client.post(
            "/auth/register",
            json={
                "username": "newbie",
                "email": "new@example.com",
                "password": USER_PASSWORD,
                "code": "123456",
            },
        )
        assert response.status_code == 403, response.text
        assert "未开放注册" in response.json()["detail"]

    async def test_smtp_settings_accept_oauth_only_registration(
        self, initialized_client
    ):
        await _provider()
        admin = await _admin_token(initialized_client)
        response = await initialized_client.patch(
            "/admin/auth-settings",
            json={
                "values": {
                    "register_enabled": 1,
                    "oauth_register_enabled": 1,
                    "smtp_enabled": 0,
                }
            },
            headers=_auth(admin),
        )
        assert response.status_code == 200, response.text

        detail = (await initialized_client.get("/auth/config")).json()["detail"]
        assert detail["auth"]["register_enabled"] is True
        assert detail["auth"]["oauth_register_enabled"] is True
        assert detail["auth"]["smtp_configured"] is False
        assert detail["auth"]["email_register_available"] is False
        assert detail["oauth_providers"] == [{"slug": "test-sso", "name": "Test SSO"}]

    async def test_smtp_enabled_requires_host_and_sender(self, initialized_client):
        admin = await _admin_token(initialized_client)
        missing_host = await initialized_client.patch(
            "/admin/auth-settings",
            json={"values": {"smtp_enabled": 1}},
            headers=_auth(admin),
        )
        assert missing_host.status_code == 400, missing_host.text
        assert "SMTP 主机" in missing_host.json()["detail"]

        missing_sender = await initialized_client.patch(
            "/admin/auth-settings",
            json={
                "values": {"smtp_enabled": 1, "smtp_host": "smtp.example.com"}
            },
            headers=_auth(admin),
        )
        assert missing_sender.status_code == 400, missing_sender.text
        assert "发件地址" in missing_sender.json()["detail"]

    async def test_smtp_password_is_masked_and_kept_on_save(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        created = await initialized_client.patch(
            "/admin/auth-settings",
            json={
                "values": {
                    "smtp_enabled": 1,
                    "smtp_host": "smtp.example.com",
                    "smtp_from": "noreply@example.com",
                    "smtp_password": "test-smtp-password",
                }
            },
            headers=_auth(admin),
        )
        assert created.status_code == 200, created.text

        fetched = await initialized_client.get(
            "/admin/auth-settings", headers=_auth(admin)
        )
        assert fetched.json()["detail"]["values"]["smtp_password"] == "••••••••"
        assert settings.smtp_password == "test-smtp-password"

        # Re-saving the masked placeholder must not erase the secret.
        updated = await initialized_client.patch(
            "/admin/auth-settings",
            json={
                "values": {
                    "smtp_password": "••••••••",
                    "smtp_host": "smtp2.example.com",
                }
            },
            headers=_auth(admin),
        )
        assert updated.status_code == 200, updated.text
        assert settings.smtp_password == "test-smtp-password"
        assert settings.smtp_host == "smtp2.example.com"


@pytest.mark.usefixtures("initialized_client")
class TestLoginSwitches:
    async def test_password_login_switch_blocks_db_users_but_not_admin(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin)
        await _set_db_config("password_login_enabled", 0)

        blocked = await initialized_client.post(
            "/auth/login", json={"account": "alice", "password": USER_PASSWORD}
        )
        assert blocked.status_code == 403, blocked.text
        assert "密码登录已被管理员关闭" in blocked.json()["detail"]

        still_admin = await initialized_client.post(
            "/auth/login",
            json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
        )
        assert still_admin.status_code == 200, still_admin.text

    async def test_email_login_switch_only_blocks_email_accounts(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin)
        await _set_db_config("email_login_enabled", 0)

        by_email = await initialized_client.post(
            "/auth/login",
            json={"account": "alice@example.com", "password": USER_PASSWORD},
        )
        assert by_email.status_code == 403, by_email.text
        assert "邮箱密码登录已关闭" in by_email.json()["detail"]

        by_username = await initialized_client.post(
            "/auth/login", json={"account": "alice", "password": USER_PASSWORD}
        )
        assert by_username.status_code == 200, by_username.text


@pytest.mark.usefixtures("initialized_client")
class TestOAuthStartGates:
    async def test_login_start_denied_when_both_switches_off(
        self, initialized_client
    ):
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start", follow_redirects=False
        )
        assert response.status_code == 403, response.text
        assert "OAuth 登录未开启" in response.json()["detail"]

    async def test_unknown_mode_is_rejected(self, initialized_client):
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start",
            params={"mode": "bogus"},
            follow_redirects=False,
        )
        assert response.status_code == 400, response.text

    async def test_bind_requires_a_logged_in_user(self, initialized_client):
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start",
            params={"mode": "bind"},
            follow_redirects=False,
        )
        assert response.status_code == 401, response.text
        assert "请先登录" in response.json()["detail"]

    async def test_environment_admin_cannot_bind(self, initialized_client):
        admin = await _admin_token(initialized_client)
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start",
            params={"mode": "bind"},
            headers=_auth(admin),
            follow_redirects=False,
        )
        assert response.status_code == 400, response.text
        assert "不支持绑定" in response.json()["detail"]

    async def test_unknown_provider_is_404(self, initialized_client):
        await _set_db_config("oauth_login_enabled", 1)
        response = await initialized_client.get(
            "/auth/oauth/nope/start", follow_redirects=False
        )
        assert response.status_code == 404, response.text

    async def test_disabled_provider_is_404(self, initialized_client):
        await _set_db_config("oauth_login_enabled", 1)
        await _provider(enabled=False)
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start", follow_redirects=False
        )
        assert response.status_code == 404, response.text

    async def test_incomplete_provider_is_400(self, initialized_client):
        await _set_db_config("oauth_login_enabled", 1)
        await _provider(client_secret="")
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start", follow_redirects=False
        )
        assert response.status_code == 400, response.text
        assert "Client ID/Secret" in response.json()["detail"]


@pytest.mark.usefixtures("initialized_client")
class TestOAuthCallbackGates:
    async def test_callback_without_state_cookie_is_rejected(self, initialized_client):
        response = await initialized_client.get(
            "/auth/oauth/callback",
            params={"code": "code", "state": "state"},
            follow_redirects=False,
        )
        assert response.status_code == 303, response.text
        assert "oauth_error" in _redirect_params(response)

    async def test_state_is_single_use(self, initialized_client, monkeypatch):
        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("oauth_register_enabled", 1)
        # 新账号创建同时受“开放注册”总开关约束（评审要求）。
        await _set_db_config("register_enabled", 1)
        await _provider()
        state = await _begin_oauth(
            initialized_client,
            monkeypatch,
            {"sub": "subject-1", "email": "oauth@example.com", "name": "OAuth User"},
        )

        first = await _callback(initialized_client, state)
        assert first.status_code == 303, first.text
        assert "ticket" in _redirect_params(first)

        second = await _callback(initialized_client, state)
        assert second.status_code == 303, second.text
        assert "oauth_error" in _redirect_params(second)

    async def test_new_oauth_account_is_refused_when_registration_is_off(
        self, initialized_client, monkeypatch
    ):
        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("oauth_register_enabled", 0)
        await _provider()
        state = await _begin_oauth(
            initialized_client,
            monkeypatch,
            {"sub": "subject-new", "email": "new@example.com", "name": "New User"},
        )

        response = await _callback(initialized_client, state)
        assert response.status_code == 303, response.text
        assert "oauth_error" in _redirect_params(response)
        assert await User.all().count() == 0
        assert await OAuthAccount.all().count() == 0

    async def test_unverified_email_is_not_auto_linked(
        self, initialized_client, monkeypatch
    ):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin)
        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("oauth_register_enabled", 0)
        await _provider()
        state = await _begin_oauth(
            initialized_client,
            monkeypatch,
            {
                "sub": "subject-taken",
                "email": "alice@example.com",
                "email_verified": False,
                "name": "Someone",
            },
        )

        response = await _callback(initialized_client, state)
        assert response.status_code == 303, response.text
        assert "oauth_error" in _redirect_params(response)
        assert await User.all().count() == 1
        assert await OAuthAccount.all().count() == 0


@pytest.mark.usefixtures("initialized_client")
class TestOAuthTickets:
    async def test_expired_ticket_is_rejected(self, initialized_client):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin)
        ticket = "expired-ticket"
        await AuthTicket.create(
            ticket_hash=hashlib.sha256(ticket.encode()).hexdigest(),
            user_id=user["id"],
            expires_at=(await get_now()).replace(year=2000),
        )

        response = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": ticket}
        )
        assert response.status_code == 400, response.text
        assert "过期" in response.json()["detail"]

    async def test_ticket_for_disabled_user_is_rejected(self, initialized_client):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin)
        await User.filter(id=user["id"]).update(status="disabled")
        ticket = "disabled-ticket"
        await AuthTicket.create(
            ticket_hash=hashlib.sha256(ticket.encode()).hexdigest(),
            user_id=user["id"],
            expires_at=(await get_now()).replace(year=2099),
        )

        response = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": ticket}
        )
        assert response.status_code == 403, response.text
        assert "禁用" in response.json()["detail"]

    async def test_ticket_for_unknown_user_is_rejected(self, initialized_client):
        ticket = "unknown-ticket"
        await AuthTicket.create(
            ticket_hash=hashlib.sha256(ticket.encode()).hexdigest(),
            user_id=123456,
            expires_at=(await get_now()).replace(year=2099),
        )

        response = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": ticket}
        )
        assert response.status_code == 403, response.text

    async def test_admin_ticket_returns_admin_session(self, initialized_client):
        ticket = "admin-ticket"
        await AuthTicket.create(
            ticket_hash=hashlib.sha256(ticket.encode()).hexdigest(),
            user_id=0,
            expires_at=(await get_now()).replace(year=2099),
        )

        response = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": ticket}
        )
        assert response.status_code == 200, response.text
        assert response.json()["detail"]["is_admin"] is True


@pytest.mark.usefixtures("initialized_client")
class TestConfigPreservation:
    async def test_auth_settings_update_keeps_unrelated_and_unknown_keys(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        record = await KeyValue.filter(key="settings").first()
        stored = dict(record.value or {})
        stored["description"] = "before"
        stored["custom_future_key"] = {"keep": True}
        record.value = stored
        await record.save()
        settings.user_config = stored

        response = await initialized_client.patch(
            "/admin/auth-settings",
            json={"values": {"description": "after"}},
            headers=_auth(admin),
        )
        assert response.status_code == 200, response.text

        record = await KeyValue.filter(key="settings").first()
        assert record.value["description"] == "after"
        assert record.value["custom_future_key"] == {"keep": True}
