"""分片上传按实际声明大小校验，拒绝短片/错长片与合并大小不符。"""

import asyncio
import datetime
import hashlib
from pathlib import Path

import pytest
from fastapi import HTTPException

from apps.base import views
from apps.base.models import FileCodes, KeyValue, StorageReservation, UploadChunk
from apps.base.services import FileUploadService
from core.settings import settings


async def _set_db_config(key: str, value):
    record = await KeyValue.filter(key="settings").first()
    config = dict(record.value or {})
    config[key] = value
    record.value = config
    await record.save()
    settings.user_config = config


async def _init_chunk(client, *, filename: str, data: bytes, chunk_size: int, upload_size: int):
    await _set_db_config("upload_size", upload_size)
    await _set_db_config("open_upload", 1)
    return await client.post(
        "/chunk/upload/init/",
        json={
            "file_name": filename,
            "file_size": len(data),
            "chunk_size": chunk_size,
            "file_hash": hashlib.sha256(data).hexdigest(),
        },
    )


async def _upload_part(client, upload_id: str, index: int, part: bytes):
    return await client.post(
        f"/chunk/upload/chunk/{upload_id}/{index}",
        files={"chunk": (f"chunk_{index}", part, "application/octet-stream")},
    )


@pytest.mark.usefixtures("initialized_client")
class TestChunkUploadSizes:
    async def test_small_tail_chunk_within_limit_succeeds(self, initialized_client):
        data = b"123456789"  # 9 bytes, chunk_size 4 => 4 + 4 + 1，尾部小于整片
        init = await _init_chunk(
            initialized_client,
            filename="near.bin",
            data=data,
            chunk_size=4,
            upload_size=10,
        )
        assert init.status_code == 200, init.text
        detail = init.json()["detail"]
        assert detail["total_chunks"] == 3
        upload_id = detail["upload_id"]

        for index, part in enumerate((data[:4], data[4:8], data[8:])):
            response = await _upload_part(initialized_client, upload_id, index, part)
            assert response.status_code == 200, response.text

        complete = await initialized_client.post(
            f"/chunk/upload/complete/{upload_id}",
            json={"expire_value": 1, "expire_style": "day"},
        )
        assert complete.status_code == 200, complete.text
        code = complete.json()["detail"]["code"]
        record = await FileCodes.filter(code=code).first()
        assert record is not None
        assert record.size == len(data)
        assert record.is_chunked is True
        download = await initialized_client.get(
            "/share/select/", params={"code": code}
        )
        assert download.status_code == 200
        assert download.content == data

        status = await initialized_client.get(f"/chunk/upload/status/{upload_id}")
        assert status.status_code == 200, status.text
        status_detail = status.json()["detail"]
        assert status_detail["completed"] is True
        assert status_detail["share_code"] == code
        assert await FileCodes.filter(upload_id=upload_id).count() == 1

    async def test_wrong_length_chunks_are_rejected_before_complete(
        self, initialized_client
    ):
        data = b"123456789"
        init = await _init_chunk(
            initialized_client,
            filename="bad.bin",
            data=data,
            chunk_size=4,
            upload_size=10,
        )
        upload_id = init.json()["detail"]["upload_id"]

        short_middle = await _upload_part(initialized_client, upload_id, 0, b"123")
        assert short_middle.status_code == 400, short_middle.text
        long_tail = await _upload_part(initialized_client, upload_id, 2, b"89")
        assert long_tail.status_code == 400, long_tail.text

        complete = await initialized_client.post(
            f"/chunk/upload/complete/{upload_id}",
            json={"expire_value": 1, "expire_style": "day"},
        )
        assert complete.status_code == 400, complete.text
        assert await FileCodes.all().count() == 0
        assert (
            await UploadChunk.filter(
                upload_id=upload_id, chunk_index__gte=0, completed=True
            ).count()
            == 0
        )

    async def test_declared_size_over_limit_rejected_at_init(self, initialized_client):
        init = await _init_chunk(
            initialized_client,
            filename="over.bin",
            data=b"12345678901",  # 11 > 10
            chunk_size=4,
            upload_size=10,
        )
        assert init.status_code == 403, init.text
        assert "超过限制" in init.json()["detail"]

    async def test_merged_file_size_mismatch_creates_no_share(
        self, db, tmp_path, monkeypatch
    ):
        monkeypatch.setattr("core.storage.local.data_root", tmp_path)
        save_path = "share/data/2026/01/01/uuid-bad/bad.bin"
        chunk_dir = tmp_path / "share/data/2026/01/01/uuid-bad/chunks/uid-bad"
        chunk_dir.mkdir(parents=True)
        parts = {0: b"AAAA", 1: b"BBBB"}
        for index, part in parts.items():
            (chunk_dir / f"{index}.part").write_bytes(part)
        common = dict(
            upload_id="uid-bad",
            file_size=7,  # 声明 7 字节，但实际分片合并为 8 字节
            chunk_size=4,
            total_chunks=2,
            file_name="bad.bin",
            save_path=save_path,
        )
        session = await UploadChunk.create(chunk_index=-1, chunk_hash="0" * 64, **common)
        for index, part in parts.items():
            await UploadChunk.create(
                chunk_index=index,
                chunk_hash=hashlib.sha256(part).hexdigest(),
                completed=True,
                **common,
            )
        with pytest.raises(HTTPException) as excinfo:
            await FileUploadService.complete_chunked_upload(
                "uid-bad", session, 1, "day"
            )
        assert excinfo.value.status_code == 400, excinfo.value.detail
        assert "大小" in str(excinfo.value.detail)
        assert await FileCodes.all().count() == 0
        assert not (tmp_path / Path(save_path)).exists()
        session = await UploadChunk.get(upload_id="uid-bad", chunk_index=-1)
        assert session.completed is False

    async def test_oversize_abort_keeps_session_and_reservation_when_cleanup_fails(
        self, db, tmp_path, monkeypatch
    ):
        monkeypatch.setattr("core.storage.local.data_root", tmp_path)
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "upload_size": 5, "storage_limit": 100},
        )
        save_path = "share/data/2026/01/01/uuid-over/over.bin"
        common = dict(
            upload_id="uid-over",
            chunk_hash="0" * 64,
            total_chunks=1,
            file_size=10,
            chunk_size=10,
            file_name="over.bin",
            save_path=save_path,
        )
        session = await UploadChunk.create(chunk_index=-1, **common)
        await UploadChunk.create(chunk_index=0, completed=True, **common)

        async def failing_clean_channels(_self, _upload_id, _save_path):
            raise RuntimeError("clean failed")

        monkeypatch.setattr(
            "core.storage.local.SystemFileStorage.clean_chunks",
            failing_clean_channels,
        )
        with pytest.raises(HTTPException) as excinfo:
            await FileUploadService.complete_chunked_upload(
                "uid-over", session, 1, "day"
            )
        assert excinfo.value.status_code == 403
        assert await UploadChunk.filter(upload_id="uid-over").count() == 2
        reservation = await StorageReservation.filter(
            token="chunk:uid-over"
        ).first()
        assert reservation is not None

    async def test_concurrent_complete_creates_only_one_share(
        self, db, monkeypatch
    ):
        common = dict(
            upload_id="uid-race",
            chunk_hash="a" * 64,
            total_chunks=2,
            file_size=8,
            chunk_size=4,
            file_name="race.bin",
            save_path="share/data/2026/01/01/uuid-race/race.bin",
        )
        session = await UploadChunk.create(chunk_index=-1, **common)
        for index in range(2):
            await UploadChunk.create(
                chunk_index=index, completed=True, **common
            )

        merge_count = 0

        class _MergeStorage:
            async def merge_chunks(
                self, _upload_id, _total_chunks, _chunk_size, save_path, _records
            ):
                nonlocal merge_count
                merge_count += 1
                await asyncio.sleep(0.05)
                return save_path, "a" * 64

            async def get_file_size(self, _save_path):
                return 8

            async def clean_chunks(self, _upload_id, _save_path):
                return None

        counter = 0

        async def fake_expire_info(_value, _style):
            nonlocal counter
            counter += 1
            return (
                datetime.datetime(2030, 1, 1),
                -1,
                0,
                f"race-{counter}",
            )

        monkeypatch.setattr(
            FileUploadService,
            "_storage",
            staticmethod(lambda: _MergeStorage()),
        )
        monkeypatch.setattr(
            "apps.base.services.get_expire_info", fake_expire_info
        )
        results = await asyncio.gather(
            FileUploadService.complete_chunked_upload(
                "uid-race", session, 1, "day"
            ),
            FileUploadService.complete_chunked_upload(
                "uid-race", session, 1, "day"
            ),
            return_exceptions=True,
        )
        successes = [r for r in results if isinstance(r, dict)]
        conflicts = [
            r
            for r in results
            if isinstance(r, HTTPException) and r.status_code == 409
        ]
        assert len(successes) == 1, results
        assert len(conflicts) == 1, results
        assert merge_count == 1
        assert await FileCodes.filter(upload_id="uid-race").count() == 1

    async def test_invalid_expire_resets_completion_claim_for_retry(
        self, db, monkeypatch
    ):
        common = dict(
            upload_id="uid-expire-retry",
            chunk_hash="b" * 64,
            total_chunks=1,
            file_size=4,
            chunk_size=4,
            file_name="retry.bin",
            save_path="share/data/2026/01/01/uuid-er/retry.bin",
        )
        session = await UploadChunk.create(chunk_index=-1, **common)
        await UploadChunk.create(chunk_index=0, completed=True, **common)

        class _Storage:
            async def merge_chunks(
                self, _upload_id, _total, _size, save_path, _records
            ):
                return save_path, "b" * 64

            async def get_file_size(self, _save_path):
                return 4

            async def clean_chunks(self, _upload_id, _save_path):
                return None

        calls = 0

        async def flaky_expire(_value, _style):
            nonlocal calls
            calls += 1
            if calls == 1:
                raise HTTPException(400, "invalid expire")
            return (
                datetime.datetime(2030, 1, 1),
                -1,
                0,
                "retry-code",
            )

        monkeypatch.setattr(
            FileUploadService, "_storage", staticmethod(lambda: _Storage())
        )
        monkeypatch.setattr(
            "apps.base.services.get_expire_info", flaky_expire
        )
        with pytest.raises(HTTPException) as excinfo:
            await FileUploadService.complete_chunked_upload(
                "uid-expire-retry", session, 0, "day"
            )
        assert excinfo.value.status_code == 400
        row = await UploadChunk.get(
            upload_id="uid-expire-retry", chunk_index=-1
        )
        assert row.completed is False

        result = await FileUploadService.complete_chunked_upload(
            "uid-expire-retry", row, 1, "day"
        )
        assert result["code"] == "retry-code"
        assert await FileCodes.filter(code="retry-code").count() == 1

    async def test_publish_failure_deletes_merged_file(
        self, db, tmp_path, monkeypatch
    ):
        monkeypatch.setattr("core.storage.local.data_root", tmp_path)
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "upload_size": 1024, "storage_limit": 0},
        )
        save_path = "share/data/2026/01/01/uuid-mf/merge.bin"
        chunk_dir = tmp_path / "share/data/2026/01/01/uuid-mf/chunks/uid-mf"
        chunk_dir.mkdir(parents=True)
        parts = {0: b"AAAA", 1: b"BBBB"}
        for index, part in parts.items():
            (chunk_dir / f"{index}.part").write_bytes(part)
        common = dict(
            upload_id="uid-mf",
            file_size=8,
            chunk_size=4,
            total_chunks=2,
            file_name="merge.bin",
            save_path=save_path,
        )
        session = await UploadChunk.create(
            chunk_index=-1, chunk_hash="f" * 64, **common
        )
        for index, part in parts.items():
            await UploadChunk.create(
                chunk_index=index,
                chunk_hash=hashlib.sha256(part).hexdigest(),
                completed=True,
                **common,
            )

        async def fake_expire_info(_value, _style):
            return (datetime.datetime(2030, 1, 1), -1, 0, "merge-fail")

        async def failing_create(cls, *args, **kwargs):
            raise RuntimeError("db write failed")

        monkeypatch.setattr(
            "apps.base.services.get_expire_info", fake_expire_info
        )
        monkeypatch.setattr(
            FileCodes, "create", classmethod(failing_create)
        )
        with pytest.raises(HTTPException) as excinfo:
            await FileUploadService.complete_chunked_upload(
                "uid-mf", session, 1, "day"
            )
        assert excinfo.value.status_code == 500
        assert not (tmp_path / Path(save_path)).exists()
        assert not chunk_dir.exists()
        assert await FileCodes.filter(upload_id="uid-mf").count() == 0
        row = await UploadChunk.get(upload_id="uid-mf", chunk_index=-1)
        assert row.completed is False

    async def test_cancel_during_chunk_save_removes_late_chunk_file(
        self, db, monkeypatch
    ):
        from apps.base import views

        save_started = asyncio.Event()
        allow_save = asyncio.Event()

        class _RacingStorage:
            def __init__(self):
                self.chunk_present = False
                self.clean_count = 0

            async def save_chunk(
                self, _upload_id, _index, _data, _hash, _save_path
            ):
                save_started.set()
                await allow_save.wait()
                self.chunk_present = True

            async def clean_chunks(self, _upload_id, _save_path):
                self.clean_count += 1
                self.chunk_present = False

            async def delete_file(self, _stored):
                return None

        storage = _RacingStorage()
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "upload_size": 1024, "storage_limit": 0},
        )
        monkeypatch.setitem(views.storages, "local", lambda: storage)
        await UploadChunk.create(
            upload_id="uid-inflight",
            chunk_index=-1,
            chunk_hash="1" * 64,
            total_chunks=1,
            file_size=4,
            chunk_size=4,
            file_name="inflight.bin",
            save_path="share/data/2026/01/01/uuid-if/inflight.bin",
        )
        await StorageReservation.create(
            token="chunk:uid-inflight",
            size=4,
            expires_at=datetime.datetime(2030, 1, 1),
        )

        class _Chunk:
            async def read(self, n: int = -1):
                return b"AAAA"

        actor = {"user_id": None, "is_guest": True}
        upload_task = asyncio.create_task(
            views.upload_chunk("uid-inflight", 0, _Chunk(), actor)
        )
        await asyncio.wait_for(save_started.wait(), 2)
        await views.cancel_upload("uid-inflight", actor)
        allow_save.set()
        with pytest.raises(HTTPException) as excinfo:
            await asyncio.wait_for(upload_task, 2)
        assert excinfo.value.status_code == 409
        assert storage.chunk_present is False
        assert storage.clean_count >= 2
        assert await UploadChunk.filter(upload_id="uid-inflight").count() == 0
        assert not await StorageReservation.filter(
            token="chunk:uid-inflight"
        ).exists()

    async def test_published_share_survives_reservation_release_failure(
        self, db, tmp_path, monkeypatch
    ):
        monkeypatch.setattr("core.storage.local.data_root", tmp_path)
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "upload_size": 1024, "storage_limit": 100},
        )
        save_path = "share/data/2026/01/01/uuid-prf/published.bin"
        chunk_dir = tmp_path / "share/data/2026/01/01/uuid-prf/chunks/uid-prf"
        chunk_dir.mkdir(parents=True)
        (chunk_dir / "0.part").write_bytes(b"AAAA")
        common = dict(
            upload_id="uid-prf",
            file_size=4,
            chunk_size=4,
            total_chunks=1,
            file_name="published.bin",
            save_path=save_path,
        )
        session = await UploadChunk.create(
            chunk_index=-1, chunk_hash="a" * 64, **common
        )
        await UploadChunk.create(
            chunk_index=0,
            chunk_hash=hashlib.sha256(b"AAAA").hexdigest(),
            completed=True,
            **common,
        )

        async def fake_expire_info(_value, _style):
            return (datetime.datetime(2030, 1, 1), -1, 0, "pub01")

        async def failing_release(_token):
            raise RuntimeError("reservation cleanup failure")

        monkeypatch.setattr(
            "apps.base.services.get_expire_info", fake_expire_info
        )
        monkeypatch.setattr(
            "apps.base.services.release_storage", failing_release
        )
        with pytest.raises(HTTPException) as excinfo:
            await FileUploadService.complete_chunked_upload(
                "uid-prf", session, 1, "day"
            )
        assert excinfo.value.status_code == 500
        assert await FileCodes.filter(upload_id="uid-prf").count() == 1
        assert (tmp_path / Path(save_path)).exists()

    async def test_late_chunk_cleanup_failure_keeps_tracking_for_retry(
        self, db, monkeypatch
    ):
        save_started = asyncio.Event()
        allow_save = asyncio.Event()

        class _FlakyCleanStorage:
            def __init__(self):
                self.chunk_present = False
                self.fail_late_cleanup = True
                self.clean_count = 0

            async def save_chunk(
                self, _upload_id, _index, _data, _hash, _save_path
            ):
                save_started.set()
                await allow_save.wait()
                self.chunk_present = True

            async def clean_chunks(self, _upload_id, _save_path):
                self.clean_count += 1
                if self.fail_late_cleanup and self.clean_count >= 2:
                    raise PermissionError("injected late cleanup failure")
                self.chunk_present = False

            async def delete_file(self, _stored):
                return None

        storage = _FlakyCleanStorage()
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "upload_size": 1024, "storage_limit": 100},
        )
        monkeypatch.setitem(views.storages, "local", lambda: storage)
        await UploadChunk.create(
            upload_id="uid-late-retry",
            chunk_index=-1,
            chunk_hash="2" * 64,
            total_chunks=1,
            file_size=4,
            chunk_size=4,
            file_name="late.bin",
            save_path="share/data/2026/01/01/uuid-lr/late.bin",
        )
        await StorageReservation.create(
            token="chunk:uid-late-retry",
            size=4,
            expires_at=datetime.datetime(2030, 1, 1),
        )

        class _Chunk:
            async def read(self, n: int = -1):
                return b"AAAA"

        actor = {"user_id": None, "is_guest": True}
        upload_task = asyncio.create_task(
            views.upload_chunk("uid-late-retry", 0, _Chunk(), actor)
        )
        await asyncio.wait_for(save_started.wait(), 2)
        await views.cancel_upload("uid-late-retry", actor)
        allow_save.set()
        with pytest.raises(HTTPException) as excinfo:
            await asyncio.wait_for(upload_task, 2)
        assert excinfo.value.status_code == 409
        assert await UploadChunk.filter(upload_id="uid-late-retry").exists()
        assert await StorageReservation.filter(
            token="chunk:uid-late-retry"
        ).exists()

        storage.fail_late_cleanup = False
        await views.cancel_upload("uid-late-retry", actor)
        assert storage.chunk_present is False
        assert not await UploadChunk.filter(upload_id="uid-late-retry").exists()
        assert not await StorageReservation.filter(
            token="chunk:uid-late-retry"
        ).exists()

    async def test_cancel_after_failed_publish_removes_residual_final_file(
        self, db, tmp_path, monkeypatch
    ):
        monkeypatch.setattr("core.storage.local.data_root", tmp_path)
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "upload_size": 1024, "storage_limit": 100},
        )
        save_path = "share/data/2026/01/01/uuid-rbc/leftover.bin"
        chunk_dir = tmp_path / "share/data/2026/01/01/uuid-rbc/chunks/uid-rbc"
        chunk_dir.mkdir(parents=True)
        (chunk_dir / "0.part").write_bytes(b"BBBB")
        common = dict(
            upload_id="uid-rbc",
            file_size=4,
            chunk_size=4,
            total_chunks=1,
            file_name="leftover.bin",
            save_path=save_path,
        )
        session = await UploadChunk.create(
            chunk_index=-1, chunk_hash="3" * 64, **common
        )
        await UploadChunk.create(
            chunk_index=0,
            chunk_hash=hashlib.sha256(b"BBBB").hexdigest(),
            completed=True,
            **common,
        )

        async def fake_expire_info(_value, _style):
            return (datetime.datetime(2030, 1, 1), -1, 0, "leftover")

        async def failing_create(_cls, *_args, **_kwargs):
            raise RuntimeError("publication failed")

        async def failing_delete(_self, _stored):
            raise PermissionError("final deletion failed")

        monkeypatch.setattr(
            "apps.base.services.get_expire_info", fake_expire_info
        )
        with monkeypatch.context() as fault:
            fault.setattr(
                FileCodes, "create", classmethod(failing_create)
            )
            fault.setattr(
                "core.storage.local.SystemFileStorage.delete_file",
                failing_delete,
            )
            with pytest.raises(HTTPException) as excinfo:
                await FileUploadService.complete_chunked_upload(
                    "uid-rbc", session, 1, "day"
                )
            assert excinfo.value.status_code == 500
        final_path = tmp_path / Path(save_path)
        assert final_path.exists()
        assert await UploadChunk.filter(upload_id="uid-rbc").exists()

        await views.cancel_upload(
            "uid-rbc", {"user_id": None, "is_guest": True}
        )
        assert not final_path.exists()
        assert not await UploadChunk.filter(upload_id="uid-rbc").exists()
        assert not await StorageReservation.filter(
            token="chunk:uid-rbc"
        ).exists()

    async def test_cancel_does_not_delete_concurrently_published_object(
        self, db, tmp_path, monkeypatch
    ):
        monkeypatch.setattr("core.storage.local.data_root", tmp_path)
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "upload_size": 1024, "storage_limit": 100},
        )
        save_path = "share/data/2026/01/01/uuid-racecc/race.bin"
        chunk_dir = tmp_path / "share/data/2026/01/01/uuid-racecc/chunks/uid-racecc"
        chunk_dir.mkdir(parents=True)
        (chunk_dir / "0.part").write_bytes(b"AAAA")
        common = dict(
            upload_id="uid-racecc",
            file_size=4,
            chunk_size=4,
            total_chunks=1,
            file_name="race.bin",
            save_path=save_path,
        )
        await UploadChunk.create(
            chunk_index=-1, chunk_hash="4" * 64, **common
        )
        await UploadChunk.create(
            chunk_index=0,
            chunk_hash=hashlib.sha256(b"AAAA").hexdigest(),
            completed=True,
            **common,
        )
        delete_entered = asyncio.Event()
        allow_delete = asyncio.Event()

        from core.storage.local import SystemFileStorage

        class _PausedDeleteStorage(SystemFileStorage):
            async def delete_file(self, stored):
                delete_entered.set()
                await allow_delete.wait()
                return await super().delete_file(stored)

        storage = _PausedDeleteStorage()
        monkeypatch.setitem(views.storages, "local", lambda: storage)
        actor = {"user_id": None, "is_guest": True}
        cancelling = asyncio.create_task(
            views.cancel_upload("uid-racecc", actor)
        )
        await asyncio.wait_for(delete_entered.wait(), 2)
        from apps.base.schemas import CompleteUploadModel

        with pytest.raises(HTTPException) as excinfo:
            await views.complete_upload(
                "uid-racecc",
                CompleteUploadModel(expire_value=1, expire_style="day"),
                "127.0.0.1",
                actor,
            )
        assert excinfo.value.status_code == 409
        allow_delete.set()
        await asyncio.wait_for(cancelling, 2)
        assert await FileCodes.filter(upload_id="uid-racecc").count() == 0
        assert not (tmp_path / Path(save_path)).exists()

    async def test_cancel_rejected_while_completion_is_publishing(
        self, db, tmp_path, monkeypatch
    ):
        from core.storage.local import SystemFileStorage

        monkeypatch.setattr("core.storage.local.data_root", tmp_path)
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "upload_size": 1024, "storage_limit": 100},
        )
        save_path = "share/data/2026/01/01/uuid-racecp/race.bin"
        chunk_dir = tmp_path / "share/data/2026/01/01/uuid-racecp/chunks/uid-racecp"
        chunk_dir.mkdir(parents=True)
        (chunk_dir / "0.part").write_bytes(b"CCCC")
        common = dict(
            upload_id="uid-racecp",
            file_size=4,
            chunk_size=4,
            total_chunks=1,
            file_name="race.bin",
            save_path=save_path,
        )
        session = await UploadChunk.create(
            chunk_index=-1, chunk_hash="5" * 64, **common
        )
        await UploadChunk.create(
            chunk_index=0,
            chunk_hash=hashlib.sha256(b"CCCC").hexdigest(),
            completed=True,
            **common,
        )
        merge_entered = asyncio.Event()
        allow_merge = asyncio.Event()

        class _PausedMergeStorage(SystemFileStorage):
            async def merge_chunks(self, *args, **kwargs):
                merge_entered.set()
                await allow_merge.wait()
                return await super().merge_chunks(*args, **kwargs)

        async def fake_expire_info(_value, _style):
            return (datetime.datetime(2030, 1, 1), -1, 0, "racecp01")

        monkeypatch.setattr(
            "apps.base.services.get_expire_info", fake_expire_info
        )
        monkeypatch.setattr(
            FileUploadService,
            "_storage",
            staticmethod(lambda: _PausedMergeStorage()),
        )
        completing = asyncio.create_task(
            FileUploadService.complete_chunked_upload(
                "uid-racecp", session, 1, "day"
            )
        )
        await asyncio.wait_for(merge_entered.wait(), 2)
        with pytest.raises(HTTPException) as excinfo:
            await views.cancel_upload(
                "uid-racecp", {"user_id": None, "is_guest": True}
            )
        assert excinfo.value.status_code == 409
        allow_merge.set()
        result = await asyncio.wait_for(completing, 2)
        assert result["code"] == "racecp01"
        assert await FileCodes.filter(upload_id="uid-racecp").count() == 1
        assert (tmp_path / Path(save_path)).exists()

    async def test_cancel_completed_upload_session_is_rejected(
        self, initialized_client
    ):
        await _set_db_config("open_upload", 1)
        await UploadChunk.create(
            upload_id="cancel-busy",
            chunk_index=-1,
            chunk_hash="c" * 64,
            total_chunks=1,
            file_size=4,
            chunk_size=4,
            file_name="busy.bin",
            save_path="share/data/2026/01/01/uuid-cb/busy.bin",
            completed=True,
        )
        response = await initialized_client.delete("/chunk/upload/cancel-busy")
        assert response.status_code == 409, response.text
        assert await UploadChunk.filter(upload_id="cancel-busy").exists()
