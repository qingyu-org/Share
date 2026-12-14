"""OAuth intent gates and the forced first password after OAuth signup.

Complements ``test_pin_auth_policy``: it covers the new behaviour the plan
introduces (intent-aware callback, restricted post-signup session), while the
pin tests keep their assertions on the pre-existing switch semantics.
"""

import urllib.parse

import pytest

import apps.base.account_views as account_views
from apps.base.models import (
    KeyValue,
    OAuthAccount,
    OAuthProvider,
    OAuthState,
    User,
)
from core.settings import settings
from tests.conftest import TEST_ADMIN_PASSWORD

USER_PASSWORD = "alice-test-password"
NEW_PASSWORD = "{{SECRET_n3wpasswd}}"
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
    return await OAuthProvider.create(**{**PROVIDER, **overrides})


async def _begin_oauth(
    client, monkeypatch, userinfo: dict, mode: str = "login", headers=None
) -> str:
    start = await client.get(
        "/auth/oauth/test-sso/start",
        params={"mode": mode},
        headers=headers or {},
        follow_redirects=False,
    )
    assert start.status_code == 302, start.text
    return urllib.parse.parse_qs(
        urllib.parse.urlparse(start.headers["location"]).query
    )["state"][0]


def _patch_userinfo(monkeypatch, userinfo: dict) -> None:
    async def fake_exchange(provider, code, redirect_uri):
        return {"access_token": "access-token"}

    async def fake_userinfo(provider, access_token):
        return userinfo

    monkeypatch.setattr(account_views, "_exchange_token", fake_exchange)
    monkeypatch.setattr(account_views, "_fetch_userinfo", fake_userinfo)


async def _callback(client, state: str, headers=None):
    return await client.get(
        "/auth/oauth/callback",
        params={"code": "auth-code", "state": state},
        headers=headers or {},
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


async def _restricted_oauth_token(
    client,
    monkeypatch,
    *,
    subject: str = "subject-restricted",
    email: str = "restricted@example.com",
) -> str:
    """Create a new OAuth user and return its password-setup session token."""
    await _set_db_config("oauth_login_enabled", 1)
    await _set_db_config("oauth_register_enabled", 1)
    await _set_db_config("register_enabled", 1)
    await _provider()
    userinfo = {"sub": subject, "email": email, "name": "Restricted"}
    state = await _begin_oauth(client, monkeypatch, userinfo, mode="register")
    _patch_userinfo(monkeypatch, userinfo)
    response = await _callback(client, state)
    ticket = _redirect_params(response)["ticket"]
    exchange = await client.post("/auth/oauth/exchange", json={"ticket": ticket})
    assert exchange.status_code == 200, exchange.text
    return exchange.json()["detail"]["token"]


@pytest.mark.usefixtures("initialized_client")
class TestOAuthIntent:
    async def test_register_intent_requires_the_registration_switch(
        self, initialized_client
    ):
        # 即使 OAuth 注册开着，站点总注册开关关闭也不能从注册入口创建账号。
        await _set_db_config("register_enabled", 0)
        await _set_db_config("oauth_register_enabled", 1)
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start",
            params={"mode": "register"},
            follow_redirects=False,
        )
        assert response.status_code == 403, response.text
        assert "未开放注册" in response.json()["detail"]

    async def test_register_intent_requires_the_oauth_register_switch(
        self, initialized_client
    ):
        await _set_db_config("register_enabled", 1)
        await _set_db_config("oauth_register_enabled", 0)
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start",
            params={"mode": "register"},
            follow_redirects=False,
        )
        assert response.status_code == 403, response.text
        assert "OAuth 注册未开启" in response.json()["detail"]

    async def test_login_intent_requires_the_oauth_login_switch(
        self, initialized_client
    ):
        # 评审报告的绕过组合：注册总开关关闭、OAuth 登录关闭、仅 OAuth 注册
        # 打开。登录入口不能发起，因此无法在回调里创建新账号。
        await _set_db_config("oauth_login_enabled", 0)
        await _set_db_config("oauth_register_enabled", 1)
        await _set_db_config("register_enabled", 0)
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start",
            params={"mode": "login"},
            follow_redirects=False,
        )
        assert response.status_code == 403, response.text
        assert "OAuth 登录未开启" in response.json()["detail"]
        assert await OAuthState.all().count() == 0

    async def test_login_intent_callback_rechecks_the_login_switch(
        self, initialized_client, monkeypatch
    ):
        # 发起授权后关闭 OAuth 登录：回调不能继续创建/登录账号。
        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("oauth_register_enabled", 1)
        await _set_db_config("register_enabled", 1)
        await _provider()
        userinfo = {"sub": "subject-new", "email": "new@example.com"}
        state = await _begin_oauth(
            initialized_client, monkeypatch, userinfo, mode="login"
        )
        await _set_db_config("oauth_login_enabled", 0)
        _patch_userinfo(monkeypatch, userinfo)
        response = await _callback(initialized_client, state)
        assert response.status_code == 303, response.text
        assert "oauth_error" in _redirect_params(response)
        assert await User.all().count() == 0
        assert await OAuthAccount.all().count() == 0

    async def test_login_intent_does_not_create_when_registration_closed(
        self, initialized_client, monkeypatch
    ):
        # 评审组合：OAuth 登录与 OAuth 注册开启，但站点总注册关闭。通过管理端
        # 保存认证设置（真实站点启用 OAuth 的唯一路径），总开关随即生效。
        admin = await _admin_token(initialized_client)
        await _provider()
        configured = await initialized_client.patch(
            "/admin/auth-settings",
            json={
                "values": {
                    "register_enabled": 0,
                    "oauth_login_enabled": 1,
                    "oauth_register_enabled": 1,
                }
            },
            headers=_auth(admin),
        )
        assert configured.status_code == 200, configured.text
        userinfo = {"sub": "subject-new", "email": "new@example.com"}
        state = await _begin_oauth(
            initialized_client, monkeypatch, userinfo, mode="login"
        )
        _patch_userinfo(monkeypatch, userinfo)
        response = await _callback(initialized_client, state)
        assert response.status_code == 303, response.text
        params = _redirect_params(response)
        # 不创建账号；ticket 只是“注册已关闭”的拒绝票据。
        assert "ticket" in params
        assert await User.all().count() == 0
        assert await OAuthAccount.all().count() == 0

        exchange = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": params["ticket"]}
        )
        assert exchange.status_code == 403, exchange.text
        assert "未开放注册" in exchange.json()["detail"]

    async def test_legacy_oauth_config_gets_the_policy_marker_on_upgrade(
        self, initialized_client, monkeypatch
    ):
        # 升级前的配置可能已启用 OAuth 却没有策略标记；启动迁移补写后，
        # 总注册开关立即对登录入口的新账号创建生效。
        from apps.base.config import ensure_auth_policy_marker

        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("oauth_register_enabled", 1)
        await _set_db_config("register_enabled", 0)
        await _provider()
        await ensure_auth_policy_marker()
        assert int(getattr(settings, "auth_policy_saved", 0) or 0) == 1

        userinfo = {"sub": "subject-new", "email": "new@example.com"}
        state = await _begin_oauth(
            initialized_client, monkeypatch, userinfo, mode="login"
        )
        _patch_userinfo(monkeypatch, userinfo)
        response = await _callback(initialized_client, state)
        params = _redirect_params(response)
        assert "ticket" in params
        assert await User.all().count() == 0
        exchange = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": params["ticket"]}
        )
        assert exchange.status_code == 403, exchange.text
        assert "未开放注册" in exchange.json()["detail"]

    async def test_bound_identity_cannot_bypass_disabled_login(
        self, initialized_client, monkeypatch
    ):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin)
        provider = await _provider()
        await OAuthAccount.create(
            provider_id=provider.id, subject="subject-bound", user_id=user["id"]
        )
        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("oauth_register_enabled", 1)
        await _set_db_config("register_enabled", 1)

        state = await _begin_oauth(
            initialized_client,
            monkeypatch,
            {"sub": "subject-bound", "email": "alice@example.com"},
        )
        # 发起授权后管理员关闭 OAuth 登录：回调必须重新校验，不能因为
        # 账号早已绑定就继续登录。
        await _set_db_config("oauth_login_enabled", 0)
        _patch_userinfo(
            monkeypatch, {"sub": "subject-bound", "email": "alice@example.com"}
        )
        response = await _callback(initialized_client, state)
        assert response.status_code == 303, response.text
        params = _redirect_params(response)
        assert "oauth_error" in params
        assert "OAuth 登录未开启" in params["oauth_error"]

    async def test_bind_callback_requires_the_initiating_session(
        self, initialized_client, monkeypatch
    ):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin)
        await _provider()
        login = await initialized_client.post(
            "/auth/login", json={"account": "alice", "password": USER_PASSWORD}
        )
        assert login.status_code == 200, login.text

        state = await _begin_oauth(
            initialized_client, monkeypatch, {"sub": "subject-bind"}, mode="bind"
        )
        _patch_userinfo(monkeypatch, {"sub": "subject-bind"})
        initialized_client.cookies.delete("fcb_session")
        response = await _callback(initialized_client, state)
        assert response.status_code == 303, response.text
        assert "oauth_error" in _redirect_params(response)


@pytest.mark.usefixtures("initialized_client")
class TestOAuthFirstPassword:
    async def test_new_oauth_user_must_set_a_password_before_using_the_api(
        self, initialized_client, monkeypatch
    ):
        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("oauth_register_enabled", 1)
        await _set_db_config("register_enabled", 1)
        await _provider()

        userinfo = {
            "sub": "subject-new",
            "email": "oauth@example.com",
            "name": "OAuth User",
        }
        state = await _begin_oauth(
            initialized_client, monkeypatch, userinfo, mode="register"
        )
        _patch_userinfo(monkeypatch, userinfo)
        response = await _callback(initialized_client, state)
        ticket = _redirect_params(response)["ticket"]

        exchange = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": ticket}
        )
        assert exchange.status_code == 200, exchange.text
        detail = exchange.json()["detail"]
        assert detail["user"]["must_change_password"] is True
        assert detail["user"]["has_password"] is False
        restricted = detail["token"]

        me = await initialized_client.get("/auth/me", headers=_auth(restricted))
        assert me.status_code == 200, me.text
        assert me.json()["detail"]["user"]["must_change_password"] is True

        blocked = await initialized_client.post(
            "/share/text/",
            data={"text": "hello", "expire_value": "1", "expire_style": "day"},
            headers=_auth(restricted),
        )
        assert blocked.status_code == 403, blocked.text
        assert blocked.json()["detail"]["code"] == "PASSWORD_SETUP_REQUIRED"

        mcp_blocked = await initialized_client.post(
            "/mcp",
            json={
                "jsonrpc": "2.0",
                "id": 1,
                "method": "tools/call",
                "params": {"name": "share_text", "arguments": {"text": "hello"}},
            },
            headers=_auth(restricted),
        )
        assert mcp_blocked.status_code == 403, mcp_blocked.text

        changed = await initialized_client.post(
            "/auth/password",
            json={"current_password": "", "new_password": NEW_PASSWORD},
            headers=_auth(restricted),
        )
        assert changed.status_code == 200, changed.text
        changed_detail = changed.json()["detail"]
        assert changed_detail["user"]["must_change_password"] is False
        assert changed_detail["user"]["has_password"] is True

        full_token = changed_detail["token"]
        allowed = await initialized_client.post(
            "/share/text/",
            data={"text": "hello", "expire_value": "1", "expire_style": "day"},
            headers=_auth(full_token),
        )
        assert allowed.status_code == 200, allowed.text

        # 设密会轮换 token_version，受限会话必须立刻失效。
        replay = await initialized_client.get("/auth/me", headers=_auth(restricted))
        assert replay.status_code == 401, replay.text

        user = await User.filter(email="oauth@example.com").first()
        assert user is not None
        assert user.must_change_password is False
        assert user.password_hash


@pytest.mark.usefixtures("initialized_client")
class TestRestrictedSessionCannotBind:
    async def test_restricted_session_cannot_start_bind(
        self, initialized_client, monkeypatch
    ):
        restricted = await _restricted_oauth_token(
            initialized_client,
            monkeypatch,
            subject="subject-restricted-bind",
            email="bind@example.com",
        )
        response = await initialized_client.get(
            "/auth/oauth/test-sso/start",
            params={"mode": "bind"},
            headers=_auth(restricted),
            follow_redirects=False,
        )
        assert response.status_code == 403, response.text
        assert response.json()["detail"]["code"] == "PASSWORD_SETUP_REQUIRED"
        assert await OAuthState.all().count() == 0

    async def test_restricted_session_cannot_complete_bind_callback(
        self, initialized_client, monkeypatch
    ):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin)
        restricted = await _restricted_oauth_token(
            initialized_client,
            monkeypatch,
            subject="subject-restricted-callback",
            email="callback@example.com",
        )
        login = await initialized_client.post(
            "/auth/login", json={"account": "alice", "password": USER_PASSWORD}
        )
        assert login.status_code == 200, login.text
        alice_token = login.json()["detail"]["token"]

        userinfo = {"sub": "subject-bind", "email_verified": True}
        state = await _begin_oauth(
            initialized_client,
            monkeypatch,
            userinfo,
            mode="bind",
            headers=_auth(alice_token),
        )
        _patch_userinfo(monkeypatch, userinfo)
        response = await _callback(
            initialized_client, state, headers=_auth(restricted)
        )
        assert response.status_code == 303, response.text
        params = _redirect_params(response)
        assert "oauth_error" in params
        assert "设置登录密码" in params["oauth_error"]
        assert await OAuthAccount.filter(subject="subject-bind").count() == 0


@pytest.mark.usefixtures("initialized_client")
class TestAuthSettingDependencies:
    async def test_email_code_login_cannot_be_enabled_without_smtp(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        response = await initialized_client.patch(
            "/admin/auth-settings",
            json={"values": {"email_code_login_enabled": 1}},
            headers=_auth(admin),
        )
        assert response.status_code == 400, response.text
        assert "SMTP" in response.json()["detail"]

    async def test_all_login_methods_off_is_refused(self, initialized_client):
        admin = await _admin_token(initialized_client)
        response = await initialized_client.patch(
            "/admin/auth-settings",
            json={
                "values": {
                    "password_login_enabled": 0,
                    "email_code_login_enabled": 0,
                    "oauth_login_enabled": 0,
                }
            },
            headers=_auth(admin),
        )
        assert response.status_code == 400, response.text
        assert "至少保留一种" in response.json()["detail"]


FORCED_PASSWORD = "TempPass12345"
CHANGED_PASSWORD = "ChangedPass67890"


@pytest.mark.usefixtures("initialized_client")
class TestForcedPasswordChange:
    async def test_admin_reset_force_change_restricts_existing_password_user(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin)
        reset = await initialized_client.post(
            f"/admin/users/{user['id']}/reset-password",
            json={"password": FORCED_PASSWORD, "force_change": True},
            headers=_auth(admin),
        )
        assert reset.status_code == 200, reset.text

        login = await initialized_client.post(
            "/auth/login",
            json={"account": "alice", "password": FORCED_PASSWORD},
        )
        assert login.status_code == 200, login.text
        detail = login.json()["detail"]
        assert detail["user"]["must_change_password"] is True
        assert detail["user"]["has_password"] is True
        restricted = detail["token"]

        me = await initialized_client.get("/auth/me", headers=_auth(restricted))
        assert me.status_code == 200, me.text
        blocked = await initialized_client.post(
            "/share/text/",
            data={"text": "hello", "expire_value": "1", "expire_style": "day"},
            headers=_auth(restricted),
        )
        assert blocked.status_code == 403, blocked.text
        assert blocked.json()["detail"]["code"] == "PASSWORD_SETUP_REQUIRED"

        wrong_current = await initialized_client.post(
            "/auth/password",
            json={
                "current_password": "wrong-password",
                "new_password": CHANGED_PASSWORD,
            },
            headers=_auth(restricted),
        )
        assert wrong_current.status_code == 400, wrong_current.text

        same_password = await initialized_client.post(
            "/auth/password",
            json={
                "current_password": FORCED_PASSWORD,
                "new_password": FORCED_PASSWORD,
            },
            headers=_auth(restricted),
        )
        assert same_password.status_code == 400, same_password.text

        changed = await initialized_client.post(
            "/auth/password",
            json={
                "current_password": FORCED_PASSWORD,
                "new_password": CHANGED_PASSWORD,
            },
            headers=_auth(restricted),
        )
        assert changed.status_code == 200, changed.text
        changed_detail = changed.json()["detail"]
        assert changed_detail["user"]["must_change_password"] is False
        full_token = changed_detail["token"]

        replay = await initialized_client.get("/auth/me", headers=_auth(restricted))
        assert replay.status_code == 401, replay.text
        allowed = await initialized_client.post(
            "/share/text/",
            data={"text": "hello", "expire_value": "1", "expire_style": "day"},
            headers=_auth(full_token),
        )
        assert allowed.status_code == 200, allowed.text
        user_row = await User.filter(id=user["id"]).first()
        assert user_row is not None
        assert user_row.must_change_password is False

    async def test_setting_must_change_restricts_an_existing_session(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin)
        login = await initialized_client.post(
            "/auth/login",
            json={"account": "alice", "password": USER_PASSWORD},
        )
        assert login.status_code == 200, login.text
        full_token = login.json()["detail"]["token"]

        patched = await initialized_client.patch(
            f"/admin/users/{user['id']}",
            json={"must_change_password": True},
            headers=_auth(admin),
        )
        assert patched.status_code == 200, patched.text
        blocked = await initialized_client.post(
            "/share/text/",
            data={"text": "hello", "expire_value": "1", "expire_style": "day"},
            headers=_auth(full_token),
        )
        assert blocked.status_code == 403, blocked.text
        assert blocked.json()["detail"]["code"] == "PASSWORD_SETUP_REQUIRED"

    async def test_database_admin_must_also_change_password(self, initialized_client):
        admin = await _admin_token(initialized_client)
        db_admin = await _create_user(
            initialized_client,
            admin,
            username="dbadmin",
            email="dbadmin@example.com",
            role="admin",
        )
        login = await initialized_client.post(
            "/auth/login",
            json={"account": "dbadmin", "password": USER_PASSWORD},
        )
        assert login.status_code == 200, login.text
        token = login.json()["detail"]["token"]
        before = await initialized_client.get("/admin/users", headers=_auth(token))
        assert before.status_code == 200, before.text

        patched = await initialized_client.patch(
            f"/admin/users/{db_admin['id']}",
            json={"must_change_password": True},
            headers=_auth(admin),
        )
        assert patched.status_code == 200, patched.text
        blocked = await initialized_client.get("/admin/users", headers=_auth(token))
        assert blocked.status_code == 403, blocked.text
        assert blocked.json()["detail"]["code"] == "PASSWORD_SETUP_REQUIRED"

    async def test_oauth_login_also_gets_restricted_session_for_forced_change(
        self, initialized_client, monkeypatch
    ):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin)
        provider = await _provider()
        await OAuthAccount.create(
            provider_id=provider.id, subject="subject-forced", user_id=user["id"]
        )
        reset = await initialized_client.post(
            f"/admin/users/{user['id']}/reset-password",
            json={"password": FORCED_PASSWORD, "force_change": True},
            headers=_auth(admin),
        )
        assert reset.status_code == 200, reset.text
        await _set_db_config("oauth_login_enabled", 1)
        userinfo = {"sub": "subject-forced", "email": "alice@example.com"}
        state = await _begin_oauth(
            initialized_client, monkeypatch, userinfo, mode="login"
        )
        _patch_userinfo(monkeypatch, userinfo)
        response = await _callback(initialized_client, state)
        ticket = _redirect_params(response)["ticket"]
        exchange = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": ticket}
        )
        assert exchange.status_code == 200, exchange.text
        detail = exchange.json()["detail"]
        assert detail["user"]["must_change_password"] is True
        assert detail["user"]["has_password"] is True
        blocked = await initialized_client.post(
            "/share/text/",
            data={"text": "hello", "expire_value": "1", "expire_style": "day"},
            headers=_auth(detail["token"]),
        )
        assert blocked.status_code == 403, blocked.text
        assert blocked.json()["detail"]["code"] == "PASSWORD_SETUP_REQUIRED"
