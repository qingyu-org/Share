"""分片数量与单个分片大小的上限校验。"""

import asyncio
import datetime
import hashlib

import pytest
from fastapi import HTTPException

from apps.base.models import KeyValue, StorageReservation, UploadChunk
from core.settings import settings
from tests.conftest import TEST_ADMIN_PASSWORD


async def _set_db_config(key: str, value):
    record = await KeyValue.filter(key="settings").first()
    config = dict(record.value or {})
    config[key] = value
    record.value = config
    await record.save()
    settings.user_config = config


async def _init(client, *, filename: str, size: int, chunk_size: int):
    return await client.post(
        "/chunk/upload/init/",
        json={
            "file_name": filename,
            "file_size": size,
            "chunk_size": chunk_size,
            "file_hash": hashlib.sha256(filename.encode()).hexdigest(),
        },
    )


@pytest.mark.usefixtures("initialized_client")
class TestChunkLimits:
    async def test_max_chunk_count_rejects_too_many_chunks(self, initialized_client):
        await _set_db_config("open_upload", 1)
        await _set_db_config("upload_size", 1000)
        await _set_db_config("max_chunk_count", 2)
        await _set_db_config("max_chunk_size", 0)

        # 9 字节 / 4 字节一片 = 3 片，超过上限 2。
        rejected = await _init(
            initialized_client, filename="many.bin", size=9, chunk_size=4
        )
        assert rejected.status_code == 400, rejected.text

        allowed = await _init(
            initialized_client, filename="two.bin", size=8, chunk_size=4
        )
        assert allowed.status_code == 200, allowed.text
        assert allowed.json()["detail"]["total_chunks"] == 2

    async def test_max_chunk_size_rejects_large_chunk(self, initialized_client):
        await _set_db_config("open_upload", 1)
        await _set_db_config("upload_size", 1000)
        await _set_db_config("max_chunk_count", 0)
        await _set_db_config("max_chunk_size", 16)

        rejected = await _init(
            initialized_client, filename="big-chunk.bin", size=32, chunk_size=32
        )
        assert rejected.status_code == 400, rejected.text

        allowed = await _init(
            initialized_client, filename="ok-chunk.bin", size=32, chunk_size=16
        )
        assert allowed.status_code == 200, allowed.text

    async def test_existing_session_part_rejected_when_chunk_size_limit_lowered(
        self, initialized_client
    ):
        await _set_db_config("open_upload", 1)
        await _set_db_config("upload_size", 1000)
        await _set_db_config("max_chunk_count", 0)
        await _set_db_config("max_chunk_size", 0)

        init = await _init(
            initialized_client, filename="shrink.bin", size=8, chunk_size=8
        )
        assert init.status_code == 200, init.text
        upload_id = init.json()["detail"]["upload_id"]

        await _set_db_config("max_chunk_size", 4)
        part = await initialized_client.post(
            f"/chunk/upload/chunk/{upload_id}/0",
            files={"chunk": ("part", b"AAAAAAAA", "application/octet-stream")},
        )
        assert part.status_code == 400, part.text

    async def test_admin_settings_reject_negative_chunk_limits(
        self, initialized_client
    ):
        login = await initialized_client.post(
            "/auth/login",
            json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
        )
        assert login.status_code == 200, login.text
        headers = {"Authorization": f"Bearer {login.json()['detail']['token']}"}

        for payload in (
            {"max_chunk_count": -1},
            {"max_chunk_size": -1},
            {"max_concurrent_chunk_uploads": -1},
        ):
            response = await initialized_client.patch(
                "/admin/auth-settings", json={"values": payload}, headers=headers
            )
            assert response.status_code == 400, response.text

        saved = await initialized_client.patch(
            "/admin/auth-settings",
            json={
                "values": {
                    "max_chunk_count": 50,
                    "max_chunk_size": 1048576,
                    "max_concurrent_chunk_uploads": 8,
                }
            },
            headers=headers,
        )
        assert saved.status_code == 200, saved.text
        assert int(settings.max_chunk_count) == 50
        assert int(settings.max_chunk_size) == 1048576
        assert int(settings.max_concurrent_chunk_uploads) == 8

    async def test_real_chunk_upload_streams_instead_of_buffering(
        self, initialized_client, monkeypatch
    ):
        from core.storage.local import SystemFileStorage

        async def forbidden_save_chunk(*args, **kwargs):
            raise AssertionError("流式分片上传不应调用整片缓存的 save_chunk")

        monkeypatch.setattr(SystemFileStorage, "save_chunk", forbidden_save_chunk)
        await _set_db_config("open_upload", 1)
        await _set_db_config("upload_size", 1000)
        await _set_db_config("max_chunk_count", 0)
        await _set_db_config("max_chunk_size", 0)

        init = await _init(
            initialized_client, filename="stream.bin", size=4, chunk_size=4
        )
        assert init.status_code == 200, init.text
        upload_id = init.json()["detail"]["upload_id"]
        part = await initialized_client.post(
            f"/chunk/upload/chunk/{upload_id}/0",
            files={"chunk": ("chunk_0", b"AAAA", "application/octet-stream")},
        )
        assert part.status_code == 200, part.text
        assert part.json()["detail"]["chunk_hash"] == hashlib.sha256(b"AAAA").hexdigest()


@pytest.mark.asyncio
async def test_active_chunk_requests_are_bounded(db, monkeypatch):
    from apps.base import views
    from apps.base.upload_state import active_chunk_request_count

    save_started = asyncio.Event()
    allow_save = asyncio.Event()

    class _BlockingStorage:
        async def save_chunk(self, _upload_id, _index, _data, _hash, _save_path):
            save_started.set()
            await allow_save.wait()

        async def clean_chunks(self, _upload_id, _save_path):
            return None

        async def delete_file(self, _stored):
            return None

    storage = _BlockingStorage()
    monkeypatch.setitem(views.storages, "local", lambda: storage)
    monkeypatch.setattr(
        settings,
        "user_config",
        {
            **settings.user_config,
            "upload_size": 1024,
            "storage_limit": 0,
            "max_concurrent_chunk_uploads": 1,
        },
    )
    await UploadChunk.create(
        upload_id="uid-concurrency",
        chunk_index=-1,
        chunk_hash="3" * 64,
        total_chunks=2,
        file_size=8,
        chunk_size=4,
        file_name="concurrency.bin",
        save_path="share/data/2026/01/01/uuid-conc/concurrency.bin",
    )
    await StorageReservation.create(
        token="chunk:uid-concurrency",
        size=8,
        expires_at=datetime.datetime(2030, 1, 1),
    )

    class _Chunk:
        async def read(self, n: int = -1):
            return b"AAAA"

    actor = {"user_id": None, "is_guest": True}
    assert active_chunk_request_count() == 0
    first = asyncio.create_task(
        views.upload_chunk("uid-concurrency", 0, _Chunk(), actor)
    )
    try:
        await asyncio.wait_for(save_started.wait(), 2)
        with pytest.raises(HTTPException) as excinfo:
            await views.upload_chunk("uid-concurrency", 1, _Chunk(), actor)
        assert excinfo.value.status_code == 503
        assert excinfo.value.detail["code"] == "CHUNK_UPLOAD_BUSY"
        assert active_chunk_request_count() == 1
    finally:
        allow_save.set()
        await asyncio.wait_for(first, 2)
    assert active_chunk_request_count() == 0
