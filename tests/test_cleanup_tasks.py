"""Tests for the data-deleting background tasks in core/tasks.py.

These are the highest-risk paths in the app (they unlink files and delete DB
rows), previously untested. The infinite ``while True`` loops are broken by
patching asyncio.sleep to raise a sentinel after the first full pass; storage
is isolated into a temp dir by patching data_root in both consumers.
"""
import asyncio
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

from tests.helpers import SettingsOverrideMixin, close_db, init_memory_db

from apps.base.models import (
    FileCodes,
    PresignUploadSession,
    StorageReservation,
    UploadChunk,
)
from apps.base.tasks import (
    clean_expired_presign_sessions,
    clean_incomplete_uploads,
    delete_expire_files,
)
from core.utils import get_now


class SleepSentinel(Exception):
    pass


class _OneRoundMixin(SettingsOverrideMixin):
    """Run one pass of a cleanup task, then escape the loop via the sleep patch."""

    async def run_one_round(self, task_coro_factory, tmpdir):
        def _sleep(seconds):
            raise SleepSentinel

        with patch("apps.base.tasks.data_root", Path(tmpdir)), patch(
            "core.storage.local.data_root", Path(tmpdir)
        ), patch("apps.base.tasks.asyncio.sleep", side_effect=_sleep):
            try:
                await task_coro_factory()
            except SleepSentinel:
                pass

    def make_physical_file(self, tmpdir, file_code, content=b"payload"):
        """Materialise the file a FileCodes row points at, under the tmp root."""
        path = Path(tmpdir) / file_code.file_path / file_code.uuid_file_name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content)
        return path


class DeleteExpireFilesTests(_OneRoundMixin, unittest.TestCase):
    def test_expired_files_and_rows_deleted_alive_kept(self):
        asyncio.run(self._scenario())

    def test_storage_delete_failure_keeps_record_for_retry(self):
        asyncio.run(self._failure_then_retry_scenario())

    async def _failure_then_retry_scenario(self):
        with TemporaryDirectory() as tmpdir:
            await init_memory_db()
            try:
                now = await get_now()
                expired = await FileCodes.create(
                    code="retry1",
                    file_path="share/data/2026/01/01",
                    uuid_file_name="uuid-retry",
                    prefix="old",
                    suffix=".bin",
                    size=10,
                    expired_at=now - __import__("datetime").timedelta(days=1),
                )
                expired_path = self.make_physical_file(tmpdir, expired)

                async def failing_delete(storage_self, file_code):
                    raise RuntimeError("storage temporarily unavailable")

                with patch(
                    "core.storage.local.SystemFileStorage.delete_file",
                    new=failing_delete,
                ):
                    await self.run_one_round(delete_expire_files, tmpdir)

                self.assertTrue(expired_path.exists())
                self.assertIsNotNone(
                    await FileCodes.filter(code="retry1").first(),
                    "存储删除失败时必须保留记录以便重试",
                )

                await self.run_one_round(delete_expire_files, tmpdir)
                self.assertFalse(expired_path.exists())
                self.assertIsNone(await FileCodes.filter(code="retry1").first())
            finally:
                await close_db()

    def test_expired_reservations_of_pending_sessions_are_kept(self):
        asyncio.run(self._reservation_scenario())

    async def _reservation_scenario(self):
        with TemporaryDirectory() as tmpdir:
            await init_memory_db()
            try:
                import datetime

                now = await get_now()
                await PresignUploadSession.create(
                    upload_id="pending-presign",
                    file_name="pending.bin",
                    file_size=64,
                    save_path="share/data/2026/01/01/uuid-pp/pending.bin",
                    mode="direct",
                    expire_value=1,
                    expire_style="day",
                    expires_at=now - datetime.timedelta(seconds=1),
                )
                await UploadChunk.create(
                    upload_id="pending-chunk",
                    chunk_index=-1,
                    chunk_hash="b" * 64,
                    file_name="pending.bin",
                    file_size=64,
                    chunk_size=64,
                    total_chunks=1,
                    save_path="share/data/2026/01/01/uuid-pc/pending.bin",
                    created_at=now - datetime.timedelta(hours=48),
                )
                expired_at = now - datetime.timedelta(seconds=1)
                for token in ("presign:pending-presign", "chunk:pending-chunk", "orphan:t"):
                    await StorageReservation.create(
                        token=token, size=64, expires_at=expired_at
                    )

                await self.run_one_round(delete_expire_files, tmpdir)

                self.assertIsNotNone(
                    await StorageReservation.filter(
                        token="presign:pending-presign"
                    ).first(),
                    "预签名会话未清理成功前必须保留其容量预留",
                )
                self.assertIsNotNone(
                    await StorageReservation.filter(token="chunk:pending-chunk").first(),
                    "分片会话未清理成功前必须保留其容量预留",
                )
                self.assertIsNone(
                    await StorageReservation.filter(token="orphan:t").first()
                )
            finally:
                await close_db()

    async def _scenario(self):
        with TemporaryDirectory() as tmpdir:
            await init_memory_db()
            try:
                now = await get_now()
                expired = await FileCodes.create(
                    code="gone1",
                    file_path="share/data/2026/01/01",
                    uuid_file_name="uuid-expired",
                    prefix="old",
                    suffix=".bin",
                    size=10,
                    expired_at=now - __import__("datetime").timedelta(days=1),
                )
                kept = await FileCodes.create(
                    code="keep1",
                    file_path="share/data/2026/01/01",
                    uuid_file_name="uuid-alive",
                    prefix="new",
                    suffix=".bin",
                    size=10,
                    expired_at=now + __import__("datetime").timedelta(days=30),
                    expired_count=1,
                )
                expired_path = self.make_physical_file(tmpdir, expired)
                kept_path = self.make_physical_file(tmpdir, kept)

                await self.run_one_round(delete_expire_files, tmpdir)

                self.assertFalse(expired_path.exists(), "过期文件应从磁盘删除")
                self.assertIsNone(await FileCodes.filter(code="gone1").first())
                self.assertTrue(kept_path.exists(), "未过期文件必须保留")
                self.assertIsNotNone(await FileCodes.filter(code="keep1").first())
            finally:
                await close_db()


class CleanIncompleteUploadsTests(_OneRoundMixin, unittest.TestCase):
    def test_stale_sessions_chunks_and_reservations_cleaned(self):
        asyncio.run(self._scenario())

    async def _scenario(self):
        with TemporaryDirectory() as tmpdir:
            await init_memory_db()
            try:
                import datetime

                stale = await UploadChunk.create(
                    upload_id="stale-uid",
                    chunk_index=-1,
                    chunk_hash="a" * 64,
                    file_name="stale.bin",
                    file_size=64,
                    chunk_size=64,
                    total_chunks=2,
                    save_path="share/data/2026/01/01/uuid-stale/stale.bin",
                    created_at=await get_now() - datetime.timedelta(hours=48),
                )
                chunks_dir = (
                    Path(tmpdir) / "share/data/2026/01/01/uuid-stale/chunks/stale-uid"
                )
                chunks_dir.mkdir(parents=True)
                (chunks_dir / "0.part").write_bytes(b"x" * 64)
                await StorageReservation.create(
                    token="chunk:stale-uid", size=64, expires_at=await get_now()
                )

                await self.run_one_round(clean_incomplete_uploads, tmpdir)

                self.assertFalse(chunks_dir.exists(), "过期会话的分片目录应被清理")
                self.assertIsNone(
                    await UploadChunk.filter(upload_id="stale-uid").first()
                )
                self.assertIsNone(
                    await StorageReservation.filter(token="chunk:stale-uid").first()
                )
                # 静默保留 stale 引用避免未使用告警（save_path 行为已由目录断言覆盖）
                del stale
            finally:
                await close_db()

    def test_local_chunk_cleanup_failure_keeps_session_and_reservation(self):
        asyncio.run(self._local_failure_then_retry())

    def test_untracked_merged_file_deleted_before_chunks(self):
        asyncio.run(self._untracked_merged_file_scenario())

    async def _untracked_merged_file_scenario(self):
        with TemporaryDirectory() as tmpdir:
            await init_memory_db()
            try:
                import datetime

                now = await get_now()
                save_path = "share/data/2026/01/01/uuid-final/orphan.bin"
                await UploadChunk.create(
                    upload_id="final-orphan",
                    chunk_index=-1,
                    chunk_hash="d" * 64,
                    file_name="orphan.bin",
                    file_size=64,
                    chunk_size=64,
                    total_chunks=1,
                    save_path=save_path,
                    created_at=now - datetime.timedelta(hours=48),
                )
                final_path = Path(tmpdir) / save_path
                final_path.parent.mkdir(parents=True, exist_ok=True)
                final_path.write_bytes(b"x" * 64)
                chunks_dir = (
                    Path(tmpdir)
                    / "share/data/2026/01/01/uuid-final/chunks/final-orphan"
                )
                chunks_dir.mkdir(parents=True)
                (chunks_dir / "0.part").write_bytes(b"x" * 64)
                await StorageReservation.create(
                    token="chunk:final-orphan",
                    size=64,
                    expires_at=now - datetime.timedelta(seconds=1),
                )

                await self.run_one_round(clean_incomplete_uploads, tmpdir)

                self.assertFalse(
                    final_path.exists(),
                    "无分享记录对应的合并文件也必须被清理任务删除",
                )
                self.assertFalse(chunks_dir.exists())
                self.assertIsNone(
                    await UploadChunk.filter(upload_id="final-orphan").first()
                )
                self.assertIsNone(
                    await StorageReservation.filter(
                        token="chunk:final-orphan"
                    ).first()
                )
            finally:
                await close_db()

    async def _local_failure_then_retry(self):
        with TemporaryDirectory() as tmpdir:
            await init_memory_db()
            try:
                import datetime

                now = await get_now()
                await UploadChunk.create(
                    upload_id="local-fail",
                    chunk_index=-1,
                    chunk_hash="c" * 64,
                    file_name="local.bin",
                    file_size=64,
                    chunk_size=64,
                    total_chunks=1,
                    save_path="share/data/2026/01/01/uuid-lf/local.bin",
                    created_at=now - datetime.timedelta(hours=48),
                )
                chunks_dir = (
                    Path(tmpdir)
                    / "share/data/2026/01/01/uuid-lf/chunks/local-fail"
                )
                chunks_dir.mkdir(parents=True)
                (chunks_dir / "0.part").write_bytes(b"x" * 64)
                await StorageReservation.create(
                    token="chunk:local-fail",
                    size=64,
                    expires_at=now - datetime.timedelta(seconds=1),
                )

                with patch(
                    "core.storage.local.shutil.rmtree",
                    side_effect=PermissionError("denied"),
                ):
                    await self.run_one_round(clean_incomplete_uploads, tmpdir)

                self.assertTrue(chunks_dir.exists())
                self.assertIsNotNone(
                    await UploadChunk.filter(upload_id="local-fail").first(),
                    "本地分片删除失败时必须保留会话",
                )
                self.assertIsNotNone(
                    await StorageReservation.filter(
                        token="chunk:local-fail"
                    ).first(),
                    "本地分片删除失败时必须保留容量预留",
                )

                await self.run_one_round(clean_incomplete_uploads, tmpdir)
                self.assertFalse(chunks_dir.exists())
                self.assertIsNone(
                    await UploadChunk.filter(upload_id="local-fail").first()
                )
                self.assertIsNone(
                    await StorageReservation.filter(
                        token="chunk:local-fail"
                    ).first()
                )
            finally:
                await close_db()


class CleanExpiredPresignSessionsTests(_OneRoundMixin, unittest.TestCase):
    def test_expired_direct_session_file_and_rows_cleaned(self):
        asyncio.run(self._scenario())

    def test_direct_delete_failure_keeps_session_and_reservation_for_retry(self):
        asyncio.run(self._failure_then_retry_scenario())

    async def _failure_then_retry_scenario(self):
        with TemporaryDirectory() as tmpdir:
            await init_memory_db()
            try:
                import datetime

                now = await get_now()
                expired_direct = await PresignUploadSession.create(
                    upload_id="presign-retry",
                    file_name="direct.bin",
                    file_size=64,
                    save_path="share/data/2026/01/01/uuid-pr/direct.bin",
                    mode="direct",
                    expire_value=1,
                    expire_style="day",
                    expires_at=now - datetime.timedelta(seconds=1),
                )
                direct_path = Path(tmpdir) / expired_direct.save_path
                direct_path.parent.mkdir(parents=True, exist_ok=True)
                direct_path.write_bytes(b"payload")
                await StorageReservation.create(
                    token="presign:presign-retry",
                    size=64,
                    expires_at=now + datetime.timedelta(minutes=5),
                )

                async def failing_delete(storage_self, file_code):
                    raise RuntimeError("storage temporarily unavailable")

                with patch(
                    "core.storage.local.SystemFileStorage.delete_file",
                    new=failing_delete,
                ):
                    await self.run_one_round(clean_expired_presign_sessions, tmpdir)

                self.assertTrue(direct_path.exists())
                self.assertIsNotNone(
                    await PresignUploadSession.filter(
                        upload_id="presign-retry"
                    ).first(),
                    "清理失败时必须保留预签名会话",
                )
                self.assertIsNotNone(
                    await StorageReservation.filter(
                        token="presign:presign-retry"
                    ).first(),
                    "清理失败时必须保留容量预留",
                )

                await self.run_one_round(clean_expired_presign_sessions, tmpdir)
                self.assertFalse(direct_path.exists())
                self.assertIsNone(
                    await PresignUploadSession.filter(
                        upload_id="presign-retry"
                    ).first()
                )
                self.assertIsNone(
                    await StorageReservation.filter(
                        token="presign:presign-retry"
                    ).first()
                )
            finally:
                await close_db()

    async def _scenario(self):
        with TemporaryDirectory() as tmpdir:
            await init_memory_db()
            try:
                import datetime

                now = await get_now()
                expired_direct = await PresignUploadSession.create(
                    upload_id="presign-direct",
                    file_name="direct.bin",
                    file_size=64,
                    save_path="share/data/2026/01/01/uuid-pd/direct.bin",
                    mode="direct",
                    expire_value=1,
                    expire_style="day",
                    expires_at=now - datetime.timedelta(seconds=1),
                )
                proxy_session = await PresignUploadSession.create(
                    upload_id="presign-proxy",
                    file_name="proxy.bin",
                    file_size=64,
                    save_path="share/data/2026/01/01/uuid-pp/proxy.bin",
                    mode="proxy",
                    expire_value=1,
                    expire_style="day",
                    expires_at=now - datetime.timedelta(seconds=1),
                )
                direct_path = Path(tmpdir) / expired_direct.save_path
                direct_path.parent.mkdir(parents=True, exist_ok=True)
                direct_path.write_bytes(b"payload")
                proxy_path = Path(tmpdir) / proxy_session.save_path

                await self.run_one_round(clean_expired_presign_sessions, tmpdir)

                self.assertFalse(direct_path.exists(), "直传模式的临时文件应被删除")
                self.assertIsNone(
                    await PresignUploadSession.filter(
                        upload_id="presign-direct"
                    ).first()
                )
                self.assertIsNone(
                    await StorageReservation.filter(
                        token="presign:presign-direct"
                    ).first()
                )
                # proxy 模式的文件可能尚未上传，任务只清记录
                self.assertIsNone(
                    await PresignUploadSession.filter(
                        upload_id="presign-proxy"
                    ).first()
                )
                if proxy_path.exists():
                    self.fail("proxy 会话文件不应被任务删除（从未上传成功）")
            finally:
                await close_db()


if __name__ == "__main__":
    unittest.main()
