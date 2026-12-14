"""清理失败时保留可重试记录，不在存储报错后丢弃数据库追踪。"""

import asyncio
import datetime
import io

import pytest
from fastapi import HTTPException
from fastapi.datastructures import Headers, UploadFile

from apps.base import account_views, services, views
from apps.base.models import FileCodes, PresignUploadSession, StorageReservation, UploadChunk, User
from apps.base.quota import (
    get_storage_usage,
    owner_storage_summary,
    release_storage,
    reserve_storage,
)
from apps.base.services import FileUploadService
from core.settings import settings
from core.utils import get_now, hash_password


class _FlakyStorage:
    def __init__(self, *, missing: bool = False):
        self.fail = True
        self.missing = missing
        self.deleted = False

    async def delete_file(self, stored):
        if self.missing and not self.deleted:
            self.deleted = True
            raise FileNotFoundError("object already gone")
        if self.fail:
            raise RuntimeError("storage temporarily unavailable")
        self.deleted = True


async def _make_presign_session(upload_id: str):
    session = await PresignUploadSession.create(
        upload_id=upload_id,
        file_name="a.bin",
        file_size=4,
        save_path="share/x/a.bin",
        mode="direct",
        expire_value=1,
        expire_style="day",
        expires_at=(await get_now()) + datetime.timedelta(minutes=5),
    )
    await StorageReservation.create(
        token=f"presign:{upload_id}",
        size=4,
        expires_at=(await get_now()) + datetime.timedelta(minutes=5),
    )
    return session


@pytest.mark.usefixtures("db")
class TestCleanupReliability:
    async def test_user_delete_keeps_record_when_storage_delete_fails(
        self, monkeypatch
    ):
        user = await User.create(
            username="cleanup-user",
            email="cleanup@example.com",
            password_hash=hash_password("{{SECRET_hbdj3sk4}}"),
        )
        file_code = await FileCodes.create(
            code="del-keep",
            owner_id=user.id,
            file_path="share/data/x",
            uuid_file_name="a.bin",
            prefix="a",
            suffix=".bin",
            size=4,
        )
        actor = {
            "id": user.id,
            "user_id": user.id,
            "username": user.username,
            "role": "user",
            "user": user,
            "is_admin": False,
            "is_guest": False,
            "ip": "127.0.0.1",
            "region": "",
        }

        async def failing_delete(storage_self, stored):
            raise RuntimeError("storage temporarily unavailable")

        monkeypatch.setattr(
            "core.storage.local.SystemFileStorage.delete_file", failing_delete
        )
        with pytest.raises(HTTPException) as excinfo:
            await account_views.delete_my_file(file_code.id, actor)
        assert excinfo.value.status_code == 503
        assert await FileCodes.filter(id=file_code.id).exists()

        async def ok_delete(storage_self, stored):
            return None

        monkeypatch.setattr(
            "core.storage.local.SystemFileStorage.delete_file", ok_delete
        )
        await account_views.delete_my_file(file_code.id, actor)
        assert not await FileCodes.filter(id=file_code.id).exists()

    async def test_local_reference_delete_never_touches_source(self, monkeypatch):
        user = await User.create(
            username="nas-user",
            email="nas@example.com",
            password_hash=hash_password("{{SECRET_hbdj3sk4}}"),
        )
        file_code = await FileCodes.create(
            code="nas-del",
            owner_id=user.id,
            file_path="local-ref",
            uuid_file_name="keep.bin",
            prefix="keep",
            suffix=".bin",
            size=4,
        )
        actor = {
            "id": user.id,
            "user_id": user.id,
            "username": user.username,
            "role": "user",
            "user": user,
            "is_admin": False,
            "is_guest": False,
            "ip": "127.0.0.1",
            "region": "",
        }

        async def should_not_be_called(storage_self, stored):
            raise AssertionError("本地引用分享不应删除源文件")

        monkeypatch.setattr(
            "core.storage.local.SystemFileStorage.delete_file",
            should_not_be_called,
        )
        await account_views.delete_my_file(file_code.id, actor)
        assert not await FileCodes.filter(id=file_code.id).exists()

    async def test_discard_presigned_upload_keeps_session_when_delete_fails(self):
        session = await _make_presign_session("discard-keep")
        storage = _FlakyStorage()
        first = await FileUploadService.discard_presigned_upload(session, storage)
        assert first is False
        assert await PresignUploadSession.filter(upload_id="discard-keep").exists()
        assert await StorageReservation.filter(token="presign:discard-keep").exists()

        storage.fail = False
        second = await FileUploadService.discard_presigned_upload(session, storage)
        assert second is True
        assert not await PresignUploadSession.filter(
            upload_id="discard-keep"
        ).exists()
        assert not await StorageReservation.filter(
            token="presign:discard-keep"
        ).exists()

    async def test_discard_presigned_upload_treats_missing_object_as_deleted(self):
        session = await _make_presign_session("discard-missing")
        storage = _FlakyStorage(missing=True)
        result = await FileUploadService.discard_presigned_upload(session, storage)
        assert result is True
        assert not await PresignUploadSession.filter(
            upload_id="discard-missing"
        ).exists()
        assert not await StorageReservation.filter(
            token="presign:discard-missing"
        ).exists()


@pytest.mark.usefixtures("db")
class TestPendingReservationCapacity:
    async def test_expired_pending_presign_reservation_still_occupies_capacity(
        self, monkeypatch
    ):
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "storage_limit": 10},
        )
        now = await get_now()
        await PresignUploadSession.create(
            upload_id="exp-presign",
            file_name="a.bin",
            file_size=10,
            save_path="share/x/a.bin",
            mode="direct",
            expire_value=1,
            expire_style="day",
            expires_at=now - datetime.timedelta(seconds=1),
        )
        await StorageReservation.create(
            token="presign:exp-presign",
            size=10,
            expires_at=now - datetime.timedelta(seconds=1),
        )
        usage = await get_storage_usage()
        assert usage["reserved"] == 10
        with pytest.raises(HTTPException) as excinfo:
            await reserve_storage("presign:new", 1, 60)
        assert excinfo.value.status_code == 507

        await StorageReservation.filter(token="presign:exp-presign").delete()
        await reserve_storage("presign:new", 1, 60)
        await release_storage("presign:new")

    async def test_expired_pending_chunk_reservation_counts_for_owner(self):
        user = await User.create(
            username="cap-owner",
            email="cap-owner@example.com",
            password_hash=hash_password("{{SECRET_hbdj3sk4}}"),
        )
        now = await get_now()
        await UploadChunk.create(
            upload_id="exp-chunk",
            chunk_index=-1,
            chunk_hash="c" * 64,
            file_name="c.bin",
            file_size=10,
            chunk_size=4,
            total_chunks=3,
            save_path="share/x/c.bin",
        )
        await StorageReservation.create(
            token="chunk:exp-chunk",
            size=10,
            owner_id=user.id,
            expires_at=now - datetime.timedelta(seconds=1),
        )
        used, reserved = await owner_storage_summary(user.id, now)
        assert used == 0
        assert reserved == 10
        with pytest.raises(HTTPException) as excinfo:
            await reserve_storage(
                "chunk:new", 1, 60, owner_id=user.id, user_limit=10
            )
        assert excinfo.value.status_code == 429
        assert excinfo.value.detail["code"] == "STORAGE_QUOTA_EXCEEDED"
        await release_storage("chunk:exp-chunk")

    async def test_local_clean_chunks_propagates_delete_errors(
        self, tmp_path, monkeypatch
    ):
        from core.storage.local import SystemFileStorage

        monkeypatch.setattr("core.storage.local.data_root", tmp_path)
        chunk_dir = tmp_path / "share" / "x" / "chunks" / "uid"
        chunk_dir.mkdir(parents=True)
        (chunk_dir / "0.part").write_bytes(b"data")

        def failing_rmtree(_path):
            raise PermissionError("denied")

        monkeypatch.setattr("core.storage.local.shutil.rmtree", failing_rmtree)
        storage = SystemFileStorage()
        with pytest.raises(PermissionError):
            await storage.clean_chunks("uid", "share/x/a.bin")

    async def test_file_share_failed_write_keeps_visible_capacity_when_cleanup_fails(
        self, monkeypatch
    ):
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "storage_limit": 100},
        )

        class _FailingStorage:
            async def save_file(self, *_args, **_kwargs):
                raise RuntimeError("save failed")

            async def delete_file(self, *_args, **_kwargs):
                raise RuntimeError("delete failed")

        storage = _FailingStorage()
        monkeypatch.setattr(
            FileUploadService, "_storage", staticmethod(lambda: storage)
        )
        upload = UploadFile(
            filename="fail.bin",
            file=io.BytesIO(b"12345"),
            headers=Headers({"content-type": "application/octet-stream"}),
        )
        with pytest.raises(RuntimeError, match="save failed"):
            await FileUploadService.create_file_share(
                upload,
                size=5,
                expire_value=1,
                expire_style="day",
            )
        record = await FileCodes.filter(uuid_file_name="fail.bin").first()
        assert record is not None
        assert record.expired_count == 0
        assert record.size == 5
        usage = await get_storage_usage()
        assert usage["used"] == 5
        assert usage["reserved"] == 0
        assert await StorageReservation.all().count() == 0
        await FileCodes.filter(id=record.id).delete()

    async def test_renewing_expired_same_token_preserves_reservation_on_reject(
        self, monkeypatch
    ):
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "storage_limit": 10},
        )
        now = await get_now()
        await FileCodes.create(code="used1", size=1, expired_count=-1)
        await UploadChunk.create(
            upload_id="renew-fail",
            chunk_index=-1,
            chunk_hash="d" * 64,
            file_name="renew.bin",
            file_size=10,
            chunk_size=10,
            total_chunks=1,
            save_path="share/x/renew.bin",
        )
        await StorageReservation.create(
            token="chunk:renew-fail",
            size=10,
            expires_at=now - datetime.timedelta(seconds=1),
        )
        with pytest.raises(HTTPException) as excinfo:
            await reserve_storage("chunk:renew-fail", 10, 60)
        assert excinfo.value.status_code == 507
        row = await StorageReservation.filter(token="chunk:renew-fail").first()
        assert row is not None
        assert row.size == 10
        assert await UploadChunk.filter(upload_id="renew-fail").exists()
        usage = await get_storage_usage()
        assert usage["used"] == 1
        assert usage["reserved"] == 10
        assert usage["available"] == 0

    async def test_renewing_expired_same_token_succeeds_when_capacity_allows(
        self, monkeypatch
    ):
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "storage_limit": 10},
        )
        now = await get_now()
        await UploadChunk.create(
            upload_id="renew-ok",
            chunk_index=-1,
            chunk_hash="e" * 64,
            file_name="renew.bin",
            file_size=10,
            chunk_size=10,
            total_chunks=1,
            save_path="share/x/renew.bin",
        )
        await StorageReservation.create(
            token="chunk:renew-ok",
            size=10,
            expires_at=now - datetime.timedelta(seconds=1),
        )
        await reserve_storage("chunk:renew-ok", 10, 60)
        assert await StorageReservation.filter(token="chunk:renew-ok").count() == 1
        row = await StorageReservation.get(token="chunk:renew-ok")
        assert row.expires_at > now
        usage = await get_storage_usage()
        assert usage["reserved"] == 10

    async def test_paused_file_save_counts_once_and_placeholder_is_inaccessible(
        self, monkeypatch
    ):
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "storage_limit": 10},
        )
        save_started = asyncio.Event()
        allow_save = asyncio.Event()

        class _PausedStorage:
            async def save_file(self, *_args, **_kwargs):
                save_started.set()
                await allow_save.wait()

            async def delete_file(self, *_args, **_kwargs):
                return None

        storage = _PausedStorage()
        monkeypatch.setattr(
            FileUploadService, "_storage", staticmethod(lambda: storage)
        )

        async def fake_expire_info(_value, _style):
            return (
                datetime.datetime(2030, 1, 1),
                1,
                0,
                "PLACE01",
            )

        monkeypatch.setattr(
            "apps.base.services.get_expire_info", fake_expire_info
        )
        upload = UploadFile(
            filename="paused.bin",
            file=io.BytesIO(b"12345"),
            headers=Headers({"content-type": "application/octet-stream"}),
        )
        task = asyncio.create_task(
            FileUploadService.create_file_share(
                upload,
                size=5,
                expire_value=1,
                expire_style="count",
            )
        )
        await asyncio.wait_for(save_started.wait(), 2)

        usage = await get_storage_usage()
        assert usage["used"] == 5
        assert usage["reserved"] == 0
        assert usage["available"] == 5
        await reserve_storage("other-upload", 5, 60)
        await release_storage("other-upload")

        placeholder = await FileCodes.filter(code="PLACE01").first()
        assert placeholder is not None
        assert await placeholder.is_expired() is True
        has, _ = await views.get_code_file_by_code("PLACE01")
        assert has is False
        assert await views.consume_file_usage(placeholder) is False

        allow_save.set()
        result = await asyncio.wait_for(task, 2)
        assert result["code"] == "PLACE01"
        record = await FileCodes.get(code="PLACE01")
        assert record.expired_count == 1
        assert (await views.get_code_file_by_code("PLACE01"))[0] is True
        assert await views.consume_file_usage(record) is True
        assert await views.consume_file_usage(record) is False
        await FileCodes.filter(id=record.id).delete()

    async def test_upload_placeholder_hidden_and_protected_from_user_delete(
        self, monkeypatch
    ):
        user = await User.create(
            username="placeholder-user",
            email="placeholder@example.com",
            password_hash=hash_password("{{SECRET_hbdj3sk4}}"),
        )
        actor = {
            "id": user.id,
            "user_id": user.id,
            "username": user.username,
            "role": "user",
            "user": user,
            "is_admin": False,
            "is_guest": False,
            "ip": "127.0.0.1",
            "region": "",
        }
        now = await get_now()
        placeholder = await FileCodes.create(
            code="uploading1",
            owner_id=user.id,
            file_path="share/data/2026/01/01",
            uuid_file_name="uploading.bin",
            prefix="uploading",
            suffix=".bin",
            size=4,
            expired_at=now + datetime.timedelta(hours=1),
            expired_count=0,
        )
        listed = await account_views.list_my_files(1, 20, "", "", actor)
        codes = [item["code"] for item in listed.detail["data"]]
        assert "uploading1" not in codes
        with pytest.raises(HTTPException) as excinfo:
            await account_views.delete_my_file(placeholder.id, actor)
        assert excinfo.value.status_code == 409
        assert await FileCodes.filter(id=placeholder.id).exists()
        await FileCodes.filter(id=placeholder.id).delete()

    async def test_deleted_placeholder_failed_write_with_delete_outage_recreates_tracking(
        self, monkeypatch
    ):
        save_started = asyncio.Event()
        allow_failure = asyncio.Event()

        class _PartialFailStorage:
            present = False

            async def save_file(self, *_args, **_kwargs):
                save_started.set()
                await allow_failure.wait()
                self.present = True
                raise OSError("injected partial-write failure")

            async def delete_file(self, *_args, **_kwargs):
                raise PermissionError("injected object-delete outage")

        storage = _PartialFailStorage()
        monkeypatch.setattr(
            FileUploadService, "_storage", staticmethod(lambda: storage)
        )
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "storage_limit": 100},
        )

        async def fake_expire_info(_value, _style):
            return (
                datetime.datetime(2030, 1, 1),
                -1,
                0,
                "partial01",
            )

        monkeypatch.setattr(
            "apps.base.services.get_expire_info", fake_expire_info
        )
        upload = UploadFile(
            filename="partial.bin",
            file=io.BytesIO(b"1234"),
            headers=Headers({"content-type": "application/octet-stream"}),
        )
        task = asyncio.create_task(
            FileUploadService.create_file_share(
                upload,
                size=4,
                expire_value=1,
                expire_style="day",
            )
        )
        await asyncio.wait_for(save_started.wait(), 2)
        placeholder = await FileCodes.get(code="partial01")
        await FileCodes.filter(id=placeholder.id).delete()
        allow_failure.set()
        with pytest.raises(OSError, match="partial-write"):
            await asyncio.wait_for(task, 2)
        assert storage.present is True
        tracking = await FileCodes.filter(
            uuid_file_name=placeholder.uuid_file_name
        ).first()
        assert tracking is not None
        assert tracking.expired_count == 0
        assert tracking.expired_at <= await get_now()
        assert not services.is_upload_placeholder(
            tracking, await get_now()
        )
        await FileCodes.filter(id=tracking.id).delete()

    async def test_placeholder_removed_mid_save_cleans_file_and_fails(
        self, monkeypatch
    ):
        save_started = asyncio.Event()
        allow_save = asyncio.Event()

        class _PausedStorage:
            present = False

            async def save_file(self, *_args, **_kwargs):
                save_started.set()
                await allow_save.wait()
                self.present = True

            async def delete_file(self, *_args, **_kwargs):
                self.present = False

        storage = _PausedStorage()
        monkeypatch.setattr(
            FileUploadService, "_storage", staticmethod(lambda: storage)
        )
        monkeypatch.setattr(
            settings,
            "user_config",
            {**settings.user_config, "storage_limit": 100},
        )

        async def fake_expire_info(_value, _style):
            return (
                datetime.datetime(2030, 1, 1),
                -1,
                0,
                "midrace01",
            )

        monkeypatch.setattr(
            "apps.base.services.get_expire_info", fake_expire_info
        )
        upload = UploadFile(
            filename="mid.bin",
            file=io.BytesIO(b"1234"),
            headers=Headers({"content-type": "application/octet-stream"}),
        )
        task = asyncio.create_task(
            FileUploadService.create_file_share(
                upload,
                size=4,
                expire_value=1,
                expire_style="day",
            )
        )
        await asyncio.wait_for(save_started.wait(), 2)
        placeholder = await FileCodes.get(code="midrace01")
        await FileCodes.filter(id=placeholder.id).delete()
        allow_save.set()
        with pytest.raises(HTTPException) as excinfo:
            await asyncio.wait_for(task, 2)
        assert excinfo.value.status_code == 409
        assert storage.present is False
        assert await FileCodes.filter(code="midrace01").count() == 0
