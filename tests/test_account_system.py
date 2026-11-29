"""Account, quota, audit and admin-console integration tests."""

import urllib.parse

import httpx
import pytest

import apps.base.account_views as account_views
from apps.base.models import KeyValue, OAuthProvider
from core.settings import settings
from tests.conftest import TEST_ADMIN_PASSWORD


async def _set_db_config(key: str, value):
    record = await KeyValue.filter(key="settings").first()
    config = dict(record.value or {})
    config[key] = value
    record.value = config
    await record.save()
    settings.user_config = config


async def _admin_token(client: httpx.AsyncClient) -> str:
    response = await client.post(
        "/auth/login",
        json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
    )
    assert response.status_code == 200, response.text
    return response.json()["detail"]["token"]


def _auth(token: str) -> dict:
    return {"Authorization": f"Bearer {token}"}


async def _create_user(client, token, **overrides):
    payload = {
        "username": "alice",
        "email": "alice@example.com",
        "password": "alice-password",
        "expire_days": 30,
        **overrides,
    }
    response = await client.post("/admin/users", json=payload, headers=_auth(token))
    assert response.status_code == 200, response.text
    return response.json()["detail"]["user"]


async def _login_user(client, username="alice", password="alice-password"):
    response = await client.post(
        "/auth/login", json={"account": username, "password": password}
    )
    assert response.status_code == 200, response.text
    return response.json()["detail"]


@pytest.mark.usefixtures("initialized_client")
class TestAdminAccountApi:
    async def test_admin_login_me_and_overview(self, initialized_client):
        token = await _admin_token(initialized_client)
        me = await initialized_client.get("/auth/me", headers=_auth(token))
        assert me.status_code == 200, me.text
        assert me.json()["detail"]["is_admin"] is True

        overview = await initialized_client.get(
            "/admin/console/overview", headers=_auth(token)
        )
        assert overview.status_code == 200, overview.text
        detail = overview.json()["detail"]
        assert detail["users"]["total"] == 0
        assert "ip2region" in detail

    async def test_create_edit_and_delete_user(self, initialized_client):
        token = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, token)
        assert user["username"] == "alice"
        assert user["has_password"] is True

        updated = await initialized_client.patch(
            f"/admin/users/{user['id']}",
            json={"status": "disabled", "daily_upload_count": 3},
            headers=_auth(token),
        )
        assert updated.status_code == 200, updated.text
        assert updated.json()["detail"]["user"]["status"] == "disabled"
        assert updated.json()["detail"]["user"]["quota_overrides"]["daily_upload_count"] == 3

        deleted = await initialized_client.delete(
            f"/admin/users/{user['id']}", headers=_auth(token)
        )
        assert deleted.status_code == 200, deleted.text
        listing = await initialized_client.get("/admin/users", headers=_auth(token))
        assert listing.json()["detail"]["total"] == 0

    async def test_admin_can_rename_a_user(self, initialized_client):
        token = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, token)

        renamed = await initialized_client.patch(
            f"/admin/users/{user['id']}",
            json={"username": "alice2"},
            headers=_auth(token),
        )
        assert renamed.status_code == 200, renamed.text
        assert renamed.json()["detail"]["user"]["username"] == "alice2"

        login = await initialized_client.post(
            "/auth/login",
            json={"account": "alice2", "password": "alice-password"},
        )
        assert login.status_code == 200, login.text
        old = await initialized_client.post(
            "/auth/login",
            json={"account": "alice", "password": "alice-password"},
        )
        assert old.status_code == 401, old.text

        other = await _create_user(
            initialized_client,
            token,
            username="bob",
            email="bob@example.com",
        )
        duplicate = await initialized_client.patch(
            f"/admin/users/{other['id']}",
            json={"username": "alice2"},
            headers=_auth(token),
        )
        assert duplicate.status_code == 409, duplicate.text

    async def test_auth_settings_update_upload_and_storage_policy(
        self, initialized_client
    ):
        token = await _admin_token(initialized_client)
        response = await initialized_client.patch(
            "/admin/auth-settings",
            json={
                "values": {
                    "upload_size": 20 * 1024 * 1024,
                    "storage_limit": 100 * 1024 * 1024,
                    "allowed_file_types": ".zip, image/*",
                    "expire_style": ["day", "count"],
                    "enable_chunk": 1,
                }
            },
            headers=_auth(token),
        )
        assert response.status_code == 200, response.text

        fetched = await initialized_client.get(
            "/admin/auth-settings", headers=_auth(token)
        )
        values = fetched.json()["detail"]["values"]
        assert values["upload_size"] == 20 * 1024 * 1024
        assert values["storage_limit"] == 100 * 1024 * 1024
        assert values["allowed_file_types"] == [".zip", "image/*"]
        assert values["expire_style"] == ["day", "count"]
        assert values["enable_chunk"] == 1

        empty = await initialized_client.patch(
            "/admin/auth-settings",
            json={"values": {"expire_style": []}},
            headers=_auth(token),
        )
        assert empty.status_code == 400, empty.text

    async def test_auth_settings_requires_a_valid_registration_method(
        self, initialized_client
    ):
        token = await _admin_token(initialized_client)
        response = await initialized_client.patch(
            "/admin/auth-settings",
            json={"values": {"register_enabled": 1, "smtp_enabled": 0}},
            headers=_auth(token),
        )
        assert response.status_code == 400, response.text

    async def test_disabling_admin_user_revokes_admin_access(self, initialized_client):
        root_token = await _admin_token(initialized_client)
        user = await _create_user(
            initialized_client,
            root_token,
            username="admin2",
            email="admin2@example.com",
            password="admin2-password",
            role="admin",
        )
        login = await initialized_client.post(
            "/auth/login",
            json={"account": "admin2", "password": "admin2-password"},
        )
        assert login.status_code == 200, login.text
        admin2_token = login.json()["detail"]["token"]
        assert (await initialized_client.get(
            "/admin/users", headers=_auth(admin2_token)
        )).status_code == 200

        disabled = await initialized_client.patch(
            f"/admin/users/{user['id']}",
            json={"status": "disabled"},
            headers=_auth(root_token),
        )
        assert disabled.status_code == 200, disabled.text
        revoked = await initialized_client.get(
            "/admin/users", headers=_auth(admin2_token)
        )
        assert revoked.status_code == 401, revoked.text

    async def test_oauth_provider_crud_masks_secret(self, initialized_client):
        token = await _admin_token(initialized_client)
        provider = {
            "slug": "qingyu-sso",
            "name": "清羽 SSO",
            "enabled": False,
            "client_id": "client-id",
            "client_secret": "super-secret",
            "auth_url": "https://sso.example.com/oauth/authorize",
            "token_url": "https://sso.example.com/oauth/token",
            "userinfo_url": "https://sso.example.com/oauth/userinfo",
            "scopes": "openid profile email",
            "id_field": "sub",
            "email_field": "email",
            "name_field": "name",
        }
        created = await initialized_client.post(
            "/admin/oauth-providers", json=provider, headers=_auth(token)
        )
        assert created.status_code == 200, created.text
        data = created.json()["detail"]["provider"]
        assert data["client_secret"] == "••••••••"
        assert data["has_client_secret"] is True

        provider["id"] = data["id"]
        provider["name"] = "清羽 SSO 2"
        provider["client_secret"] = ""
        patched = await initialized_client.patch(
            f"/admin/oauth-providers/{data['id']}",
            json=provider,
            headers=_auth(token),
        )
        assert patched.status_code == 200, patched.text
        assert patched.json()["detail"]["provider"]["name"] == "清羽 SSO 2"


@pytest.mark.usefixtures("initialized_client")
class TestOAuthFlow:
    async def test_callback_creates_user_and_exchanges_one_time_ticket(
        self, initialized_client, monkeypatch
    ):
        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("oauth_register_enabled", 1)
        # 任何入口创建新账号都要求站点开放注册（评审要求）；此处只补前置
        # 开关，断言未改动。
        await _set_db_config("register_enabled", 1)
        await OAuthProvider.create(
            slug="test-sso",
            name="Test SSO",
            enabled=True,
            client_id="client",
            client_secret="secret",
            auth_url="https://sso.example.com/authorize",
            token_url="https://sso.example.com/token",
            userinfo_url="https://sso.example.com/userinfo",
        )
        start = await initialized_client.get(
            "/auth/oauth/test-sso/start", follow_redirects=False
        )
        assert start.status_code == 302, start.text
        start_url = start.headers["location"]
        state = urllib.parse.parse_qs(
            urllib.parse.urlparse(start_url).query
        )["state"][0]

        async def fake_exchange(provider, code, redirect_uri):
            assert code == "auth-code"
            return {"access_token": "access-token"}

        async def fake_userinfo(provider, access_token):
            assert access_token == "access-token"
            return {"sub": "subject-1", "email": "oauth@example.com", "name": "OAuth User"}

        monkeypatch.setattr(account_views, "_exchange_token", fake_exchange)
        monkeypatch.setattr(account_views, "_fetch_userinfo", fake_userinfo)

        response = await initialized_client.get(
            "/auth/oauth/callback",
            params={"code": "auth-code", "state": state},
            follow_redirects=False,
        )
        assert response.status_code == 303, response.text
        location = response.headers["location"]
        assert location.startswith("/console/#/oauth?")
        ticket = urllib.parse.parse_qs(
            location.split("?", 1)[1]
        )["ticket"][0]

        exchange = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": ticket}
        )
        assert exchange.status_code == 200, exchange.text
        detail = exchange.json()["detail"]
        assert detail["is_admin"] is False
        assert detail["user"]["email"] == "oauth@example.com"
        me = await initialized_client.get(
            "/auth/me", headers=_auth(detail["token"])
        )
        assert me.status_code == 200, me.text
        assert me.json()["detail"]["user"]["username"] == "OAuthUser"

        replay = await initialized_client.post(
            "/auth/oauth/exchange", json={"ticket": ticket}
        )
        assert replay.status_code == 400, replay.text


@pytest.mark.usefixtures("initialized_client")
class TestUserUploadAndQuota:
    async def test_user_upload_is_attributed_and_logged(self, initialized_client):
        admin_token = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin_token)
        user_token = (await _login_user(initialized_client))["token"]
        await _set_db_config("open_upload", 0)

        response = await initialized_client.post(
            "/share/text/",
            data={"text": "hello user", "expire_value": "1", "expire_style": "day"},
            headers=_auth(user_token),
        )
        assert response.status_code == 200, response.text

        overview = await initialized_client.get(
            "/user/overview", headers=_auth(user_token)
        )
        detail = overview.json()["detail"]
        assert detail["usage"]["usage"]["upload_count"] == 1
        assert detail["held_files"]["count"] == 1

        logs = await initialized_client.get(
            "/admin/logs", params={"kind": "upload"}, headers=_auth(admin_token)
        )
        rows = logs.json()["detail"]["data"]
        assert rows and rows[0]["username"] == "alice"
        assert rows[0]["file_code"]

    async def test_permanent_share_is_active_filter(self, initialized_client):
        admin_token = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin_token)
        user_token = (await _login_user(initialized_client))["token"]
        await _set_db_config("open_upload", 1)
        share = await initialized_client.post(
            "/share/text/",
            data={"text": "forever", "expire_value": "1", "expire_style": "forever"},
            headers=_auth(user_token),
        )
        assert share.status_code == 200, share.text
        active = await initialized_client.get(
            "/user/files", params={"status": "active"}, headers=_auth(user_token)
        )
        assert active.json()["detail"]["total"] == 1
        expired = await initialized_client.get(
            "/user/files", params={"status": "expired"}, headers=_auth(user_token)
        )
        assert expired.json()["detail"]["total"] == 0

    async def test_guest_upload_can_be_disabled(self, initialized_client):
        await _set_db_config("open_upload", 0)
        response = await initialized_client.post(
            "/share/text/",
            data={"text": "guest", "expire_value": "1", "expire_style": "day"},
        )
        assert response.status_code == 403, response.text

    async def test_daily_upload_count_quota(self, initialized_client):
        admin_token = await _admin_token(initialized_client)
        await _create_user(
            initialized_client, admin_token, daily_upload_count=1
        )
        user_token = (await _login_user(initialized_client))["token"]
        await _set_db_config("open_upload", 0)

        first = await initialized_client.post(
            "/share/text/",
            data={"text": "one", "expire_value": "1", "expire_style": "day"},
            headers=_auth(user_token),
        )
        assert first.status_code == 200, first.text
        second = await initialized_client.post(
            "/share/text/",
            data={"text": "two", "expire_value": "1", "expire_style": "day"},
            headers=_auth(user_token),
        )
        assert second.status_code == 429, second.text
        assert second.json()["detail"]["code"] == "QUOTA_EXCEEDED"

    async def test_daily_download_count_quota(self, initialized_client):
        admin_token = await _admin_token(initialized_client)
        await _create_user(
            initialized_client, admin_token, daily_download_count=1
        )
        user_token = (await _login_user(initialized_client))["token"]

        share = await initialized_client.post(
            "/share/text/",
            data={"text": "download me", "expire_value": "1", "expire_style": "day"},
            headers=_auth(user_token),
        )
        code = share.json()["detail"]["code"]
        await _set_db_config("open_upload", 0)

        first = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(user_token)
        )
        assert first.status_code == 200, first.text
        second = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(user_token)
        )
        assert second.status_code == 429, second.text

    async def test_download_requires_login_when_enabled(self, initialized_client):
        share = await initialized_client.post(
            "/share/text/",
            data={"text": "login download", "expire_value": "1", "expire_style": "day"},
        )
        code = share.json()["detail"]["code"]
        await _set_db_config("download_require_login", 1)
        response = await initialized_client.post("/share/select", json={"code": code})
        assert response.status_code == 403, response.text

    async def test_repeated_password_failures_lock_the_account(
        self, initialized_client
    ):
        admin_token = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin_token)

        for _ in range(4):
            wrong = await initialized_client.post(
                "/auth/login",
                json={"account": "alice", "password": "wrong-password"},
            )
            assert wrong.status_code == 401, wrong.text

        fifth = await initialized_client.post(
            "/auth/login",
            json={"account": "alice", "password": "wrong-password"},
        )
        assert fifth.status_code == 423, fifth.text

        # 锁定期间即使密码正确也不能登录。
        locked = await initialized_client.post(
            "/auth/login",
            json={"account": "alice", "password": "alice-password"},
        )
        assert locked.status_code == 423, locked.text

        # 管理员可以立即解锁。
        unlocked = await initialized_client.post(
            f"/admin/users/{user['id']}/unlock", headers=_auth(admin_token)
        )
        assert unlocked.status_code == 200, unlocked.text

        ok = await initialized_client.post(
            "/auth/login",
            json={"account": "alice", "password": "alice-password"},
        )
        assert ok.status_code == 200, ok.text

        from apps.base.models import User

        stored = await User.get(id=user["id"])
        assert stored.failed_login_count == 0
        assert stored.locked_until is None

    async def test_renewal_cannot_exceed_max_valid_days(self, initialized_client):
        admin_token = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin_token, expire_days=1)
        user_token = (await _login_user(initialized_client))["token"]
        await _set_db_config("max_user_valid_days", 2)
        await _set_db_config("renew_days", 1)

        first = await initialized_client.post(
            "/user/renew", headers=_auth(user_token)
        )
        assert first.status_code == 200, first.text
        second = await initialized_client.post(
            "/user/renew", headers=_auth(user_token)
        )
        assert second.status_code == 409, second.text
        detail = await initialized_client.get(
            f"/admin/users/{user['id']}", headers=_auth(admin_token)
        )
        assert detail.status_code == 200
