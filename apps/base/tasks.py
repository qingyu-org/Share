# @Time    : 2023/8/15 22:00
# @Author  : Lan
# @File    : tasks.py
# @Software: PyCharm
import asyncio
import datetime
import os

from tortoise.expressions import Q

from apps.base.models import (
    AccessLog,
    AuthTicket,
    DailyUsage,
    EmailCode,
    FileCodes,
    OAuthState,
    PresignUploadSession,
    StorageReservation,
    UploadChunk,
)
from apps.base.utils import ip_limit, get_chunk_file_path_name
from apps.base.config import refresh_settings
from core.logger import logger
from core.settings import settings, data_root
from core.storage import FileStorageInterface, StoredFile, storages
from apps.base.services import delete_stored_object, stored_file_of
from apps.base.local_share import should_skip_storage_delete
from core.utils import get_now

async def delete_expire_files():
    while True:
        try:
            await refresh_settings()
            file_storage: FileStorageInterface = storages[settings.file_storage]()
            # 遍历 share目录下的所有文件夹，删除空的文件夹，并判断父目录是否为空，如果为空也删除
            if settings.file_storage == "local":
                for root, dirs, files in os.walk(f"{data_root}/share/data"):
                    if not dirs and not files:
                        os.rmdir(root)
            await ip_limit["error"].remove_expired_ip()
            await ip_limit["metadata"].remove_expired_ip()
            await ip_limit["upload"].remove_expired_ip()
            now = await get_now()
            # 过期预留清理：仍被分片/预签名会话引用的预留必须等对应清理任务
            # 成功删除存储对象后再释放，否则重试期间会丢失容量占用记录。
            expired_reservations = await StorageReservation.filter(
                expires_at__lte=now
            ).all()
            for reservation in expired_reservations:
                token = reservation.token or ""
                if token.startswith("presign:"):
                    if await PresignUploadSession.filter(
                        upload_id=token.split(":", 1)[1]
                    ).exists():
                        continue
                elif token.startswith("chunk:"):
                    if await UploadChunk.filter(
                        upload_id=token.split(":", 1)[1]
                    ).exists():
                        continue
                await StorageReservation.filter(id=reservation.id).delete()
            expire_data = await FileCodes.filter(
                Q(expired_at__lt=now)
                | Q(expired_count=0, expired_at__lte=now)
                | Q(expired_count=0, expired_at__isnull=True)
            ).all()
            for exp in expire_data:
                if not should_skip_storage_delete(exp):
                    try:
                        await delete_stored_object(file_storage, stored_file_of(exp))
                    except Exception as e:
                        # 存储删除失败时保留记录，记录仍处于过期不可访问状态，
                        # 由本轮任务下次运行继续重试，避免远端对象成为孤儿。
                        logger.error(f"删除过期文件失败 code={exp.code}: {e}")
                        continue
                try:
                    await exp.delete()
                except Exception as e:
                    logger.error(f"删除记录失败 code={exp.code}: {e}")
        except Exception as e:
            logger.error(e)
        finally:
            await asyncio.sleep(600)


async def clean_incomplete_uploads():
    while True:
        try:
            await refresh_settings()
            file_storage: FileStorageInterface = storages[settings.file_storage]()
            expire_hours = getattr(settings, "chunk_expire_hours", 24)
            now = await get_now()
            expire_time = now - datetime.timedelta(hours=expire_hours)
            expired_sessions = await UploadChunk.filter(
                chunk_index=-1, created_at__lt=expire_time
            ).all()

            for session in expired_sessions:
                try:
                    save_path = session.save_path
                    if not save_path:
                        _, _, _, _, save_path = await get_chunk_file_path_name(
                            session.file_name, session.upload_id
                        )
                    # 合并成功但分享记录未创建/分享已删除时，最终文件也需一并
                    # 清理；有分享记录时最终文件归分享所有，不能在这里删除。
                    if not await FileCodes.filter(
                        upload_id=session.upload_id
                    ).exists():
                        final_path = os.path.dirname(save_path) if save_path else ""
                        final_name = os.path.basename(save_path) if save_path else ""
                        if final_name:
                            await delete_stored_object(
                                file_storage,
                                StoredFile(
                                    file_path=final_path,
                                    uuid_file_name=final_name,
                                ),
                            )
                    await file_storage.clean_chunks(session.upload_id, save_path)
                except Exception as e:
                    logger.error(
                        f"清理分片文件失败 upload_id={session.upload_id}: {e}"
                    )
                    # 存储清理失败（包括部分删除）时保留记录，下轮继续重试。
                    continue

                try:
                    await UploadChunk.filter(upload_id=session.upload_id).delete()
                    await StorageReservation.filter(
                        token=f"chunk:{session.upload_id}"
                    ).delete()
                    logger.info(f"已清理过期上传会话 upload_id={session.upload_id}")
                except Exception as e:
                    logger.error(
                        f"删除分片记录失败 upload_id={session.upload_id}: {e}"
                    )

        except Exception as e:
            logger.error(f"清理未完成上传任务异常: {e}")
        finally:
            await asyncio.sleep(3600)


async def clean_account_data():
    """清理过期的验证码、OAuth 状态与超过保留期的审计日志。"""
    while True:
        try:
            await refresh_settings()
            now = await get_now()
            retention_days = max(1, int(getattr(settings, "log_retention_days", 30) or 30))
            await AccessLog.filter(
                created_at__lt=now - datetime.timedelta(days=retention_days)
            ).delete()
            await EmailCode.filter(expires_at__lt=now).delete()
            await OAuthState.filter(expires_at__lt=now).delete()
            await AuthTicket.filter(expires_at__lt=now).delete()
            # 日用量只用于配额判断与近 30 天趋势，保留一年足够排查问题。
            await DailyUsage.filter(
                day__lt=(now - datetime.timedelta(days=400)).date()
            ).delete()
        except Exception as e:
            logger.error(f"清理账户数据异常: {e}")
        finally:
            await asyncio.sleep(3600)


async def prepare_ip2region():
    """启动时按需下载 ip2region 数据库（不阻塞应用启动）。"""
    try:
        from apps.base.ip_region import ensure_xdb

        await ensure_xdb()
    except Exception as e:
        logger.warning("准备 ip2region 数据库失败: %s", e)


async def clean_expired_presign_sessions():
    while True:
        try:
            await refresh_settings()
            storage: FileStorageInterface = storages[settings.file_storage]()
            now = await get_now()
            expired_sessions = await PresignUploadSession.filter(
                expires_at__lt=now
            ).all()
            for session in expired_sessions:
                if session.mode == "direct":
                    try:
                        await delete_stored_object(
                            storage,
                            StoredFile(
                                file_path=os.path.dirname(session.save_path),
                                uuid_file_name=os.path.basename(session.save_path),
                            ),
                        )
                    except Exception as e:
                        logger.error(
                            "清理过期直传文件失败 "
                            f"upload_id={session.upload_id}: {e}"
                        )
                        # 删除失败保留会话与预留，下一轮继续重试。
                        continue
                try:
                    await session.delete()
                    await StorageReservation.filter(
                        token=f"presign:{session.upload_id}"
                    ).delete()
                except Exception as e:
                    logger.error(
                        f"删除过期预签名会话失败 upload_id={session.upload_id}: {e}"
                    )
        except Exception as e:
            logger.error(f"清理过期预签名会话异常: {e}")
        finally:
            await asyncio.sleep(900)
