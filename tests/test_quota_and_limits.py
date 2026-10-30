"""单用户累计配额与次数式过期上限。"""

import pytest

from apps.base.models import KeyValue
from core.settings import settings
from tests.conftest import TEST_ADMIN_PASSWORD

USER_PASSWORD = "{{SECRET_4vn8wlqk}}"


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


async def _user_token(client) -> str:
    response = await client.post(
        "/auth/login", json={"account": "alice", "password": USER_PASSWORD}
    )
    assert response.status_code == 200, response.text
    return response.json()["detail"]["token"]


async def _share_text(client, token, text: str, expire_style: str = "day", expire_value: int = 1):
    return await client.post(
        "/share/text/",
        data={"text": text, "expire_value": expire_value, "expire_style": expire_style},
        headers=_auth(token) if token else {},
    )


@pytest.mark.usefixtures("initialized_client")
class TestLifetimeQuotas:
    async def test_total_download_bytes_limit(self, initialized_client):
        admin_token = await _admin_token(initialized_client)
        await _create_user(
            initialized_client, admin_token, download_bytes_limit=5
        )
        user_token = await _user_token(initialized_client)

        share = await _share_text(initialized_client, user_token, "12345")
        assert share.status_code == 200, share.text
        code = share.json()["detail"]["code"]

        first = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(user_token)
        )
        assert first.status_code == 200, first.text

        second = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(user_token)
        )
        assert second.status_code == 429, second.text
        assert second.json()["detail"]["code"] == "TOTAL_QUOTA_EXCEEDED"

    async def test_storage_bytes_limit_blocks_upload(self, initialized_client):
        admin_token = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin_token, storage_bytes_limit=5)
        user_token = await _user_token(initialized_client)

        blocked = await _share_text(initialized_client, user_token, "123456")
        assert blocked.status_code == 429, blocked.text
        assert blocked.json()["detail"]["code"] == "STORAGE_QUOTA_EXCEEDED"

        allowed = await _share_text(initialized_client, user_token, "12345")
        assert allowed.status_code == 200, allowed.text

    async def test_storage_limit_counts_current_files(self, initialized_client):
        admin_token = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin_token, storage_bytes_limit=10)
        user_token = await _user_token(initialized_client)

        first = await _share_text(initialized_client, user_token, "12345")
        assert first.status_code == 200, first.text
        second = await _share_text(initialized_client, user_token, "123456")
        assert second.status_code == 429, second.text


@pytest.mark.usefixtures("initialized_client")
class TestExpireCountCap:
    async def test_count_over_cap_is_rejected(self, initialized_client):
        await _set_db_config("max_expire_count", 3)

        blocked = await _share_text(
            initialized_client, None, "count", expire_style="count", expire_value=4
        )
        assert blocked.status_code == 400, blocked.text

        allowed = await _share_text(
            initialized_client, None, "count", expire_style="count", expire_value=3
        )
        assert allowed.status_code == 200, allowed.text

    async def test_admin_settings_validates_max_expire_count(self, initialized_client):
        admin_token = await _admin_token(initialized_client)
        response = await initialized_client.patch(
            "/admin/auth-settings",
            json={"values": {"max_expire_count": 0}},
            headers=_auth(admin_token),
        )
        assert response.status_code == 400, response.text
