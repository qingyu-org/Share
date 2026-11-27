"""Characterization tests for per-owner file isolation and admin boundaries.

The planned account work must keep personal file listings and deletions scoped
to the acting account, including when an administrator uses personal mode.
"""

import pytest

from apps.base.models import FileCodes, KeyValue
from core.settings import settings
from tests.conftest import TEST_ADMIN_PASSWORD

USER_PASSWORD = "alice-test-password"
SECOND_PASSWORD = "ops-test-password"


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


async def _create_user(client, token, username: str, email: str, **overrides) -> dict:
    payload = {
        "username": username,
        "email": email,
        "password": USER_PASSWORD,
        "expire_days": 30,
        **overrides,
    }
    response = await client.post("/admin/users", json=payload, headers=_auth(token))
    assert response.status_code == 200, response.text
    return response.json()["detail"]["user"]


async def _login(client, account: str, password: str = USER_PASSWORD) -> str:
    response = await client.post(
        "/auth/login", json={"account": account, "password": password}
    )
    assert response.status_code == 200, response.text
    return response.json()["detail"]["token"]


async def _share_text(client, token: str, text: str) -> str:
    response = await client.post(
        "/share/text/",
        data={"text": text, "expire_value": "1", "expire_style": "day"},
        headers=_auth(token),
    )
    assert response.status_code == 200, response.text
    return response.json()["detail"]["code"]


async def _my_files(client, token: str) -> dict:
    response = await client.get("/user/files", headers=_auth(token))
    assert response.status_code == 200, response.text
    return response.json()["detail"]


@pytest.mark.usefixtures("initialized_client")
class TestPersonalFileIsolation:
    async def test_users_only_see_and_delete_their_own_files(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin, "alice", "alice@example.com")
        await _create_user(
            initialized_client,
            admin,
            "bob",
            "bob@example.com",
            password=SECOND_PASSWORD,
        )
        alice = await _login(initialized_client, "alice")
        bob = await _login(initialized_client, "bob", SECOND_PASSWORD)
        await _set_db_config("open_upload", 0)

        alice_code = await _share_text(initialized_client, alice, "alice file")
        bob_code = await _share_text(initialized_client, bob, "bob file")

        alice_files = await _my_files(initialized_client, alice)
        assert alice_files["total"] == 1
        assert [row["code"] for row in alice_files["data"]] == [alice_code]

        bob_files = await _my_files(initialized_client, bob)
        assert bob_files["total"] == 1
        assert [row["code"] for row in bob_files["data"]] == [bob_code]

        bob_row = await FileCodes.get(code=bob_code)
        cross_delete = await initialized_client.delete(
            f"/user/files/{bob_row.id}", headers=_auth(alice)
        )
        assert cross_delete.status_code == 404, cross_delete.text
        assert await FileCodes.filter(id=bob_row.id).exists()
        assert (await _my_files(initialized_client, bob))["total"] == 1

    async def test_guests_cannot_read_personal_files(self, initialized_client):
        response = await initialized_client.get("/user/files")
        assert response.status_code == 401, response.text

    async def test_regular_users_cannot_reach_admin_api(self, initialized_client):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin, "alice", "alice@example.com")
        alice = await _login(initialized_client, "alice")

        response = await initialized_client.get("/admin/users", headers=_auth(alice))
        assert response.status_code == 401, response.text


@pytest.mark.usefixtures("initialized_client")
class TestAdminPersonalMode:
    async def test_database_admin_sees_only_own_files_in_personal_mode(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin, "alice", "alice@example.com")
        alice = await _login(initialized_client, "alice")
        await _create_user(
            initialized_client,
            admin,
            "ops",
            "ops@example.com",
            role="admin",
            password=SECOND_PASSWORD,
        )
        ops = await _login(initialized_client, "ops", SECOND_PASSWORD)
        await _set_db_config("open_upload", 0)

        await _share_text(initialized_client, alice, "alice file")
        ops_code = await _share_text(initialized_client, ops, "ops file")

        ops_files = await _my_files(initialized_client, ops)
        assert ops_files["total"] == 1
        assert [row["code"] for row in ops_files["data"]] == [ops_code]

        overview = await initialized_client.get(
            "/user/overview", headers=_auth(ops)
        )
        assert overview.status_code == 200, overview.text
        assert overview.json()["detail"]["is_admin"] is True
        assert overview.json()["detail"]["held_files"]["count"] == 1

        # Admin capability is still available in management mode.
        users = await initialized_client.get("/admin/users", headers=_auth(ops))
        assert users.status_code == 200, users.text
        assert users.json()["detail"]["total"] == 2

    async def test_environment_admin_personal_files_use_uid_zero(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin, "alice", "alice@example.com")
        alice = await _login(initialized_client, "alice")
        await _set_db_config("open_upload", 0)
        await _share_text(initialized_client, alice, "alice file")

        admin_code = await _share_text(initialized_client, admin, "admin file")
        stored = await FileCodes.get(code=admin_code)
        assert stored.owner_id == 0

        admin_files = await _my_files(initialized_client, admin)
        assert admin_files["total"] == 1
        assert [row["code"] for row in admin_files["data"]] == [admin_code]

        overview = await initialized_client.get(
            "/user/overview", headers=_auth(admin)
        )
        assert overview.status_code == 200, overview.text
        assert overview.json()["detail"]["held_files"]["count"] == 1
