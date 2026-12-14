"""并发配额准入：剩余一份额度时同一用户至多一个请求获准，拒绝不留下计数。"""

import asyncio
import hashlib

import pytest

import apps.base.accounts as accounts
from apps.base.models import DailyUsage, FileCodes, KeyValue, User
from core.settings import settings
from core.utils import hash_password
from tests.conftest import TEST_ADMIN_PASSWORD

USER_PASSWORD = "{{SECRET_g8wftv2n}}"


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
        "/auth/login",
        json={"account": "alice", "password": USER_PASSWORD},
    )
    assert response.status_code == 200, response.text
    return response.json()["detail"]["token"]


async def _usage(user_id: int) -> DailyUsage | None:
    return await DailyUsage.filter(user_id=user_id).order_by("-day").first()


@pytest.mark.usefixtures("initialized_client")
class TestQuotaAdmissionConcurrency:
    async def test_daily_upload_count_admits_at_most_one(self, initialized_client):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin, daily_upload_count=1)
        token = await _user_token(initialized_client)

        responses = await asyncio.gather(
            *(
                initialized_client.post(
                    "/share/text/",
                    data={
                        "text": value,
                        "expire_value": "1",
                        "expire_style": "day",
                    },
                    headers=_auth(token),
                )
                for value in ("one", "two")
            )
        )
        statuses = sorted(response.status_code for response in responses)
        assert statuses == [200, 429], [r.text for r in responses]
        rejected = next(r for r in responses if r.status_code == 429)
        assert rejected.json()["detail"]["code"] == "QUOTA_EXCEEDED"
        usage = await _usage(user["id"])
        assert usage is not None
        assert usage.upload_count == 1
        assert usage.upload_bytes == 3
        assert await FileCodes.filter(owner_id=user["id"]).count() == 1

    async def test_daily_upload_bytes_admits_at_most_one(self, initialized_client):
        admin = await _admin_token(initialized_client)
        user = await _create_user(initialized_client, admin, daily_upload_bytes=5)
        token = await _user_token(initialized_client)

        responses = await asyncio.gather(
            *(
                initialized_client.post(
                    "/share/text/",
                    data={
                        "text": "1234",
                        "expire_value": "1",
                        "expire_style": "day",
                    },
                    headers=_auth(token),
                )
                for _ in range(2)
            )
        )
        assert sorted(r.status_code for r in responses) == [200, 429]
        usage = await _usage(user["id"])
        assert usage is not None
        assert usage.upload_bytes == 4
        assert usage.upload_count == 1

    async def test_storage_quota_admits_at_most_one_and_rolls_back_counters(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        user = await _create_user(
            initialized_client, admin, storage_bytes_limit=5
        )
        token = await _user_token(initialized_client)

        responses = await asyncio.gather(
            *(
                initialized_client.post(
                    "/share/text/",
                    data={
                        "text": "1234",
                        "expire_value": "1",
                        "expire_style": "day",
                    },
                    headers=_auth(token),
                )
                for _ in range(2)
            )
        )
        assert sorted(r.status_code for r in responses) == [200, 429]
        rejected = next(r for r in responses if r.status_code == 429)
        assert rejected.json()["detail"]["code"] == "STORAGE_QUOTA_EXCEEDED"
        usage = await _usage(user["id"])
        assert usage is not None
        assert usage.upload_bytes == 4
        assert usage.upload_count == 1
        assert await FileCodes.filter(owner_id=user["id"]).count() == 1

    async def test_lifetime_download_limit_admits_at_most_one(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        user = await _create_user(
            initialized_client, admin, download_bytes_limit=5
        )
        token = await _user_token(initialized_client)
        share = await initialized_client.post(
            "/share/text/",
            data={"text": "12345", "expire_value": "1", "expire_style": "day"},
            headers=_auth(token),
        )
        assert share.status_code == 200, share.text
        code = share.json()["detail"]["code"]

        responses = await asyncio.gather(
            *(
                initialized_client.get(
                    "/share/select/",
                    params={"code": code},
                    headers=_auth(token),
                )
                for _ in range(2)
            )
        )
        assert sorted(r.status_code for r in responses) == [200, 429]
        rejected = next(r for r in responses if r.status_code == 429)
        assert rejected.json()["detail"]["code"] == "TOTAL_QUOTA_EXCEEDED"
        usage = await _usage(user["id"])
        assert usage is not None
        assert usage.download_bytes == 5
        assert usage.download_count == 1
        row = await User.filter(id=user["id"]).first()
        assert row is not None
        assert row.download_bytes_total == 5
        assert row.download_count_total == 1
        file_row = await FileCodes.filter(code=code).first()
        assert file_row is not None
        assert file_row.used_count == 1

    async def test_chunk_complete_at_exact_storage_limit_not_double_counted(
        self, initialized_client
    ):
        admin = await _admin_token(initialized_client)
        user = await _create_user(
            initialized_client, admin, storage_bytes_limit=9
        )
        token = await _user_token(initialized_client)
        data = b"123456789"
        init_payload = {
            "file_name": "exact.bin",
            "file_size": len(data),
            "chunk_size": 4,
            "file_hash": hashlib.sha256(data).hexdigest(),
        }
        init = await initialized_client.post(
            "/chunk/upload/init/", json=init_payload, headers=_auth(token)
        )
        assert init.status_code == 200, init.text
        upload_id = init.json()["detail"]["upload_id"]

        # 已有会话预留已占用全部个人额度：重复初始化不应把同一预留再计一次。
        resumed = await initialized_client.post(
            "/chunk/upload/init/", json=init_payload, headers=_auth(token)
        )
        assert resumed.status_code == 200, resumed.text
        assert resumed.json()["detail"]["upload_id"] == upload_id

        for index, part in enumerate((data[:4], data[4:8], data[8:])):
            response = await initialized_client.post(
                f"/chunk/upload/chunk/{upload_id}/{index}",
                files={
                    "chunk": (f"chunk_{index}", part, "application/octet-stream")
                },
                headers=_auth(token),
            )
            assert response.status_code == 200, response.text

        complete = await initialized_client.post(
            f"/chunk/upload/complete/{upload_id}",
            json={"expire_value": 1, "expire_style": "day"},
            headers=_auth(token),
        )
        assert complete.status_code == 200, complete.text
        assert await FileCodes.filter(owner_id=user["id"]).count() == 1
        usage = await _usage(user["id"])
        assert usage is not None
        assert usage.upload_bytes == len(data)
        assert usage.upload_count == 1


@pytest.mark.usefixtures("db")
async def test_download_quota_releases_daily_count_when_lifetime_update_fails(
    monkeypatch,
):
    user = await User.create(
        username="dl-fail",
        email="dl-fail@example.com",
        password_hash=hash_password("{{SECRET_hbdj3sk4}}"),
    )
    actor = {
        "id": user.id,
        "user_id": user.id,
        "username": user.username,
        "role": "user",
        "is_admin": False,
        "user": user,
    }

    def failing_filter(*_args, **_kwargs):
        raise RuntimeError("lifetime update failed")

    monkeypatch.setattr(User, "filter", failing_filter)
    with pytest.raises(RuntimeError, match="lifetime update failed"):
        await accounts.enforce_download_quota(actor, 4)
    usage = await DailyUsage.filter(user_id=user.id).first()
    assert usage is not None
    assert usage.download_bytes == 0
    assert usage.download_count == 0
