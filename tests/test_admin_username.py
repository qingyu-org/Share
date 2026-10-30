"""管理员账号名：初始化可自定义、可改名、旧名称立即失效。"""

import pytest

from tests.conftest import TEST_ADMIN_PASSWORD


async def _login(client, account, password):
    return await client.post(
        "/auth/login", json={"account": account, "password": password}
    )


async def _admin_token(client):
    response = await _login(client, "admin", TEST_ADMIN_PASSWORD)
    assert response.status_code == 200, response.text
    return response.json()["detail"]["token"]


@pytest.mark.asyncio
async def test_setup_accepts_a_custom_admin_username(client):
    response = await client.post(
        "/setup",
        json={
            "admin_username": "owner",
            "admin_password": TEST_ADMIN_PASSWORD,
            "confirm_password": TEST_ADMIN_PASSWORD,
            "site_name": "custom-admin",
            "expire_style": ["day", "forever", "count"],
        },
        headers={"Accept": "application/json"},
    )
    assert response.status_code == 200, response.text

    login = await _login(client, "owner", TEST_ADMIN_PASSWORD)
    assert login.status_code == 200, login.text
    assert login.json()["detail"]["is_admin"] is True
    assert login.json()["detail"]["user"]["username"] == "owner"

    # 默认的 admin 不再是管理员账号，也不存在同名普通用户。
    old = await _login(client, "admin", TEST_ADMIN_PASSWORD)
    assert old.status_code == 401, old.text

    me = await client.get("/auth/me")
    assert me.status_code == 200
    assert me.json()["detail"]["user"]["username"] == "owner"


@pytest.mark.usefixtures("initialized_client")
class TestRenameAdmin:
    async def test_rename_admin_username(self, initialized_client):
        token = await _admin_token(initialized_client)
        response = await initialized_client.post(
            "/admin/username",
            json={
                "current_password": TEST_ADMIN_PASSWORD,
                "username": "owner",
            },
            headers={"Authorization": f"Bearer {token}"},
        )
        assert response.status_code == 200, response.text
        assert response.json()["detail"]["user"]["username"] == "owner"

        # 新名称可登录，旧名称不再被当作管理员。
        new_login = await _login(initialized_client, "owner", TEST_ADMIN_PASSWORD)
        assert new_login.status_code == 200, new_login.text
        old_login = await _login(initialized_client, "admin", TEST_ADMIN_PASSWORD)
        assert old_login.status_code == 401, old_login.text

        me = await initialized_client.get("/auth/me")
        assert me.status_code == 200
        assert me.json()["detail"]["user"]["username"] == "owner"

        # 管理操作可以用 kind=admin 统一筛选。
        new_token = response.json()["detail"]["token"]
        logs = await initialized_client.get(
            "/admin/logs",
            params={"kind": "admin"},
            headers={"Authorization": f"Bearer {new_token}"},
        )
        assert logs.status_code == 200, logs.text
        assert logs.json()["detail"]["total"] >= 1

    async def test_rename_rejects_a_name_used_by_a_user(self, initialized_client):
        token = await _admin_token(initialized_client)
        created = await initialized_client.post(
            "/admin/users",
            json={
                "username": "owner",
                "email": "owner@example.com",
                "password": "{{SECRET_j7m2xqvd}}",
                "expire_days": 30,
            },
            headers={"Authorization": f"Bearer {token}"},
        )
        assert created.status_code == 200, created.text

        response = await initialized_client.post(
            "/admin/username",
            json={
                "current_password": TEST_ADMIN_PASSWORD,
                "username": "owner",
            },
            headers={"Authorization": f"Bearer {token}"},
        )
        assert response.status_code == 409, response.text

    async def test_database_admin_cannot_rename_the_site_admin(
        self, initialized_client
    ):
        root_token = await _admin_token(initialized_client)
        created = await initialized_client.post(
            "/admin/users",
            json={
                "username": "admin2",
                "email": "admin2@example.com",
                "password": "{{SECRET_d8wq2rkm}}",
                "role": "admin",
                "expire_days": 30,
            },
            headers={"Authorization": f"Bearer {root_token}"},
        )
        assert created.status_code == 200, created.text
        login = await _login(initialized_client, "admin2", "{{SECRET_d8wq2rkm}}")
        assert login.status_code == 200, login.text
        admin2_token = login.json()["detail"]["token"]

        response = await initialized_client.post(
            "/admin/username",
            json={
                "current_password": "{{SECRET_d8wq2rkm}}",
                "username": "hijack",
            },
            headers={"Authorization": f"Bearer {admin2_token}"},
        )
        assert response.status_code == 403, response.text

    async def test_rename_requires_the_current_password(self, initialized_client):
        token = await _admin_token(initialized_client)
        response = await initialized_client.post(
            "/admin/username",
            json={"current_password": "{{SECRET_qz3n8wka}}", "username": "owner"},
            headers={"Authorization": f"Bearer {token}"},
        )
        assert response.status_code == 400, response.text
