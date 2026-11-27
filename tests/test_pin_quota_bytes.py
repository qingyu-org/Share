"""Characterization tests for upload limits and write-path login gates.

These pin observable contracts that the planned refactor must preserve:
status codes, the ``QUOTA_EXCEEDED`` detail shape, the NULL/0/positive quota
semantics, per-day reset, "only successful traffic is counted", and the same
login requirement on every write entry point. They are written against the
current implementation and must pass unchanged.
"""

import datetime

import pytest

from apps.base.models import DailyUsage, FileCodes, KeyValue, StorageReservation
from core.settings import settings
from tests.conftest import TEST_ADMIN_PASSWORD

USER_PASSWORD = "alice-test-password"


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


async def _login(client, account: str = "alice", password: str = USER_PASSWORD) -> str:
    response = await client.post(
        "/auth/login", json={"account": account, "password": password}
    )
    assert response.status_code == 200, response.text
    return response.json()["detail"]["token"]


async def _share_text(client, token: str | None, text: str):
    return await client.post(
        "/share/text/",
        data={"text": text, "expire_value": "1", "expire_style": "day"},
        headers=_auth(token) if token else {},
    )


async def _usage(user_id: int) -> DailyUsage | None:
    return await DailyUsage.filter(user_id=user_id).order_by("-day").first()


@pytest.mark.usefixtures("initialized_client")
class TestDailyUploadBytes:
    async def test_boundary_and_quota_error(self, initialized_client):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin, daily_upload_bytes=5)
        token = await _login(initialized_client)
        await _set_db_config("open_upload", 0)

        first = await _share_text(initialized_client, token, "12345")
        assert first.status_code == 200, first.text
        usage = await _usage(user["id"])
        assert usage is not None
        assert usage.upload_bytes == 5
        assert usage.upload_count == 1

        second = await _share_text(initialized_client, token, "1")
        assert second.status_code == 429, second.text
        detail = second.json()["detail"]
        assert detail["code"] == "QUOTA_EXCEEDED"
        assert "上传流量" in detail["message"]
        assert "5" in detail["message"]

        # A rejected upload must not create a share or consume more bytes.
        assert await FileCodes.filter(owner_id=user["id"]).count() == 1
        usage = await _usage(user["id"])
        assert usage.upload_bytes == 5
        assert usage.upload_count == 1

    async def test_null_override_inherits_global_default(self, initialized_client):
        await _set_db_config("default_daily_upload_bytes", 5)
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin)
        token = await _login(initialized_client)
        await _set_db_config("open_upload", 0)

        allowed = await _share_text(initialized_client, token, "12345")
        assert allowed.status_code == 200, allowed.text
        blocked = await _share_text(initialized_client, token, "1")
        assert blocked.status_code == 429, blocked.text
        usage = await _usage(user["id"])
        assert usage.upload_bytes == 5

    async def test_zero_override_is_unlimited_even_with_global_default(
        self, initialized_client
    ):
        await _set_db_config("default_daily_upload_bytes", 1)
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin, daily_upload_bytes=0)
        token = await _login(initialized_client)
        await _set_db_config("open_upload", 0)

        for _ in range(2):
            response = await _share_text(initialized_client, token, "12345")
            assert response.status_code == 200, response.text

    async def test_database_admin_is_exempt(self, initialized_client):
        await _set_db_config("default_daily_upload_bytes", 1)
        admin = await _admin_token(initialized_client)
        await _create_user(
            initialized_client,
            admin,
            username="admin2",
            email="admin2@example.com",
            role="admin",
        )
        token = await _login(initialized_client, account="admin2")
        await _set_db_config("open_upload", 0)

        response = await _share_text(initialized_client, token, "12345")
        assert response.status_code == 200, response.text

    async def test_guest_upload_creates_no_daily_usage(self, initialized_client):
        await _set_db_config("open_upload", 1)

        response = await _share_text(initialized_client, None, "guest")
        assert response.status_code == 200, response.text
        assert await DailyUsage.all().count() == 0

    async def test_rejected_storage_upload_does_not_consume_daily_bytes(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        user = await _create_user(
            initialized_client, admin, storage_bytes_limit=5
        )
        token = await _login(initialized_client)
        await _set_db_config("open_upload", 0)

        blocked = await _share_text(initialized_client, token, "123456")
        assert blocked.status_code == 429, blocked.text
        assert blocked.json()["detail"]["code"] == "STORAGE_QUOTA_EXCEEDED"
        # The check may create an empty usage row, but no bytes are counted.
        usage = await _usage(user["id"])
        assert usage is None or usage.upload_bytes == 0
        assert usage is None or usage.upload_count == 0

    async def test_usage_resets_on_next_calendar_day(
        self, initialized_client, monkeypatch
    ):
        import apps.base.accounts as accounts_module

        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin, daily_upload_bytes=5)
        token = await _login(initialized_client)
        await _set_db_config("open_upload", 0)

        day_one = datetime.datetime(
            2026, 11, 27, 12, 0, tzinfo=datetime.timezone(datetime.timedelta(hours=8))
        )

        async def fake_day_one():
            return day_one

        monkeypatch.setattr(accounts_module, "get_now", fake_day_one)
        first = await _share_text(initialized_client, token, "12345")
        assert first.status_code == 200, first.text
        blocked = await _share_text(initialized_client, token, "1")
        assert blocked.status_code == 429, blocked.text

        async def fake_day_two():
            return day_one + datetime.timedelta(days=1)

        monkeypatch.setattr(accounts_module, "get_now", fake_day_two)
        next_day = await _share_text(initialized_client, token, "1")
        assert next_day.status_code == 200, next_day.text


@pytest.mark.usefixtures("initialized_client")
class TestDailyDownloadBytes:
    async def test_boundary_and_quota_error(self, initialized_client):
        admin = await _admin_token(initialized_client)
        user = await _create_user(
            initialized_client, admin, daily_download_bytes=5
        )
        token = await _login(initialized_client)
        share = await _share_text(initialized_client, token, "12345")
        assert share.status_code == 200, share.text
        code = share.json()["detail"]["code"]

        first = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(token)
        )
        assert first.status_code == 200, first.text
        usage = await _usage(user["id"])
        assert usage.download_bytes == 5
        assert usage.download_count == 1

        second = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(token)
        )
        assert second.status_code == 429, second.text
        detail = second.json()["detail"]
        assert detail["code"] == "QUOTA_EXCEEDED"
        assert "下载流量" in detail["message"]

    async def test_null_override_inherits_global_default(self, initialized_client):
        await _set_db_config("default_daily_download_bytes", 5)
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin)
        token = await _login(initialized_client)

        share = await _share_text(initialized_client, token, "12345")
        code = share.json()["detail"]["code"]
        first = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(token)
        )
        assert first.status_code == 200, first.text
        second = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(token)
        )
        assert second.status_code == 429, second.text

    async def test_failed_second_download_is_not_counted(self, initialized_client):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin)
        token = await _login(initialized_client)

        share = await initialized_client.post(
            "/share/text/",
            data={"text": "12345", "expire_value": "1", "expire_style": "count"},
            headers=_auth(token),
        )
        assert share.status_code == 200, share.text
        code = share.json()["detail"]["code"]

        first = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(token)
        )
        assert first.status_code == 200, first.text
        exhausted = await initialized_client.get(
            "/share/select/", params={"code": code}, headers=_auth(token)
        )
        assert exhausted.json()["code"] == 404

        usage = await _usage(user["id"])
        assert usage.download_bytes == 5
        assert usage.download_count == 1


@pytest.mark.usefixtures("initialized_client")
class TestUploadSizeLimit:
    async def test_file_over_global_limit_is_rejected_without_side_effects(
        self, initialized_client
    ):
        await _set_db_config("upload_size", 5)
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin)
        token = await _login(initialized_client)
        await _set_db_config("open_upload", 0)

        blocked = await initialized_client.post(
            "/share/file/",
            data={"expire_value": "1", "expire_style": "day"},
            files={"file": ("big.bin", b"123456", "application/octet-stream")},
            headers=_auth(token),
        )
        assert blocked.status_code == 403, blocked.text
        assert "超过限制" in blocked.json()["detail"]
        assert await FileCodes.filter(owner_id=user["id"]).count() == 0
        assert await _usage(user["id"]) is None

        allowed = await initialized_client.post(
            "/share/file/",
            data={"expire_value": "1", "expire_style": "day"},
            files={"file": ("ok.bin", b"12345", "application/octet-stream")},
            headers=_auth(token),
        )
        assert allowed.status_code == 200, allowed.text

    async def test_chunk_and_presign_init_apply_the_same_limit(
        self, initialized_client
    ):
        await _set_db_config("upload_size", 5)
        admin = await _admin_token(initialized_client)
        await _create_user(initialized_client, admin)
        token = await _login(initialized_client)
        await _set_db_config("open_upload", 0)

        chunk = await initialized_client.post(
            "/chunk/upload/init/",
            json={
                "file_name": "big.bin",
                "chunk_size": 4,
                "file_size": 6,
                "file_hash": "0" * 64,
            },
            headers=_auth(token),
        )
        assert chunk.status_code == 403, chunk.text
        assert "超过限制" in chunk.json()["detail"]

        presign = await initialized_client.post(
            "/presign/upload/init",
            json={"file_name": "big.bin", "file_size": 6},
            headers=_auth(token),
        )
        assert presign.status_code == 403, presign.text
        assert "超过限制" in presign.json()["detail"]

        # Rejections happen before a reservation is written.
        assert await StorageReservation.all().count() == 0


@pytest.mark.usefixtures("initialized_client")
class TestWritePathLoginGate:
    async def test_all_write_paths_require_login_when_guest_upload_is_off(
        self, initialized_client
    ):
        await _set_db_config("open_upload", 0)

        text = await initialized_client.post(
            "/share/text/",
            data={"text": "guest", "expire_value": "1", "expire_style": "day"},
        )
        assert text.status_code == 403, text.text
        assert text.json()["detail"]["code"] == "LOGIN_REQUIRED"

        file = await initialized_client.post(
            "/share/file/",
            data={"expire_value": "1", "expire_style": "day"},
            files={"file": ("guest.bin", b"1234", "application/octet-stream")},
        )
        assert file.status_code == 403, file.text
        assert file.json()["detail"]["code"] == "LOGIN_REQUIRED"

        chunk = await initialized_client.post(
            "/chunk/upload/init/",
            json={
                "file_name": "guest.bin",
                "chunk_size": 4,
                "file_size": 4,
                "file_hash": "0" * 64,
            },
        )
        assert chunk.status_code == 403, chunk.text
        assert chunk.json()["detail"]["code"] == "LOGIN_REQUIRED"

        presign = await initialized_client.post(
            "/presign/upload/init",
            json={"file_name": "guest.bin", "file_size": 4},
        )
        assert presign.status_code == 403, presign.text
        assert presign.json()["detail"]["code"] == "LOGIN_REQUIRED"

    async def test_guest_chunk_and_presign_initials_work_when_upload_is_open(
        self, initialized_client
    ):
        await _set_db_config("open_upload", 1)

        chunk = await initialized_client.post(
            "/chunk/upload/init/",
            json={
                "file_name": "guest.bin",
                "chunk_size": 4,
                "file_size": 4,
                "file_hash": "0" * 64,
            },
        )
        assert chunk.status_code == 200, chunk.text
        assert chunk.json()["detail"]["upload_id"]

        presign = await initialized_client.post(
            "/presign/upload/init",
            json={"file_name": "guest.bin", "file_size": 4},
        )
        assert presign.status_code == 200, presign.text
        assert presign.json()["detail"]["mode"] == "proxy"

    async def test_download_gate_reuses_the_login_required_code(
        self, initialized_client
    ):
        share = await _share_text(initialized_client, None, "public")
        assert share.status_code == 200, share.text
        code = share.json()["detail"]["code"]
        await _set_db_config("download_require_login", 1)

        blocked = await initialized_client.post(
            "/share/select", json={"code": code}
        )
        assert blocked.status_code == 403, blocked.text
        assert blocked.json()["detail"]["code"] == "LOGIN_REQUIRED"
