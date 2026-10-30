"""OAuth redirect_uri 不能信任请求 Host 头（Host header injection）。"""

import urllib.parse

import pytest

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


async def _provider() -> OAuthProvider:
    return await OAuthProvider.create(
        slug="test-sso",
        name="Test SSO",
        enabled=True,
        client_id="client",
        client_secret="secret",
        auth_url="https://sso.example.com/authorize",
        token_url="https://sso.example.com/token",
        userinfo_url="https://sso.example.com/userinfo",
    )


def _redirect_uri(location: str) -> str:
    query = urllib.parse.parse_qs(urllib.parse.urlparse(location).query)
    return query["redirect_uri"][0]


@pytest.mark.usefixtures("initialized_client")
class TestOAuthRedirectUri:
    async def test_configured_public_url_wins_over_host_header(
        self, initialized_client
    ):
        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("public_url", "https://files.example.com")
        await _provider()

        response = await initialized_client.get(
            "/auth/oauth/test-sso/start",
            headers={"Host": "evil.example"},
            follow_redirects=False,
        )
        assert response.status_code == 302, response.text
        assert (
            _redirect_uri(response.headers["location"])
            == "https://files.example.com/auth/oauth/callback"
        )

    async def test_without_public_url_falls_back_to_request_host(
        self, initialized_client
    ):
        await _set_db_config("oauth_login_enabled", 1)
        await _set_db_config("public_url", "")
        await _provider()

        response = await initialized_client.get(
            "/auth/oauth/test-sso/start", follow_redirects=False
        )
        assert response.status_code == 302, response.text
        assert (
            _redirect_uri(response.headers["location"])
            == "http://test/auth/oauth/callback"
        )

    async def test_admin_settings_reject_non_root_public_url(
        self, initialized_client
    ):
        login = await initialized_client.post(
            "/auth/login",
            json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
        )
        token = login.json()["detail"]["token"]
        response = await initialized_client.patch(
            "/admin/auth-settings",
            json={"values": {"public_url": "https://files.example.com/path"}},
            headers={"Authorization": f"Bearer {token}"},
        )
        assert response.status_code == 400, response.text

    async def test_admin_settings_accept_and_normalize_public_url(
        self, initialized_client
    ):
        login = await initialized_client.post(
            "/auth/login",
            json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
        )
        token = login.json()["detail"]["token"]
        response = await initialized_client.patch(
            "/admin/auth-settings",
            json={"values": {"public_url": "https://files.example.com/"}},
            headers={"Authorization": f"Bearer {token}"},
        )
        assert response.status_code == 200, response.text
        fetched = await initialized_client.get(
            "/admin/auth-settings",
            headers={"Authorization": f"Bearer {token}"},
        )
        assert fetched.json()["detail"]["values"]["public_url"] == (
            "https://files.example.com"
        )
