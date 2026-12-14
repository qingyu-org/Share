"""apps.base service layer: upload orchestration shared by share/chunk/presign.

Handlers in views.py keep HTTP concerns (form parsing, session lookup, status
codes for malformed requests, rate limiting); this module owns the business
workflow: quota reservation, storage writes, share-record creation, and
failure rollback/cleanup.
"""
import datetime
import os

from fastapi import HTTPException, UploadFile
from fastapi.responses import FileResponse, Response, StreamingResponse
from tortoise.transactions import in_transaction

from core.errors import StorageError
from core.logger import logger
from core.settings import settings
from core.storage import FileStorageInterface, StoredDownload, StoredFile, storages
from core.utils import get_now

from apps.base.file_validation import validate_upload_file
from apps.base.local_share import build_local_ref_download, is_local_ref
from apps.base.models import FileCodes, PresignUploadSession, UploadChunk
from apps.base.quota import release_storage, reserve_storage
from apps.base.upload_state import (
    _has_active_chunk_uploads,
    _is_upload_cancelling,
    claim_chunk_completion,
    release_chunk_completion,
)
from apps.base.utils import build_file_path, get_expire_info

import uuid

# 预签名上传会话有效期（秒）
PRESIGN_SESSION_EXPIRES = 900  # 15分钟

_MISSING_OBJECT_MARKERS = (
    "notfound",
    "not found",
    "not_found",
    "nosuchkey",
    "no such key",
    "itemnotfound",
    "does not exist",
    "no such file",
)


def is_upload_placeholder(
    file_code: FileCodes, now: datetime.datetime
) -> bool:
    """普通上传落盘期间的占位记录：次数为 0 且到期时间仍在未来。"""
    if int(file_code.expired_count or 0) != 0:
        return False
    if file_code.expired_at is None:
        return False
    return file_code.expired_at > now


def _is_missing_object_error(exc: Exception) -> bool:
    if isinstance(exc, FileNotFoundError):
        return True
    status = getattr(exc, "status_code", None)
    if isinstance(exc, StorageError) and status == 404:
        return True
    if str(status or "") == "404":
        return True
    text = f"{type(exc).__name__} {exc}".lower()
    if any(marker in text for marker in _MISSING_OBJECT_MARKERS):
        return True
    response = getattr(exc, "response", None)
    if isinstance(response, dict):
        code = str(
            (response.get("Error") or {}).get("Code", "")
            if isinstance(response.get("Error"), dict)
            else ""
        )
        if code.lower() in {"404", "nosuchkey", "notfound", "itemnotfound"}:
            return True
    return False


async def delete_stored_object(
    storage: FileStorageInterface, stored: StoredFile
) -> None:
    """删除存储对象；对象已不存在视为成功，其余错误向上抛出。

    删除失败时调用方必须保留数据库记录/预留，交给定时任务或用户重试，
    避免远端对象失去追踪变成孤儿。
    """
    try:
        await storage.delete_file(stored)
    except Exception as exc:
        if _is_missing_object_error(exc):
            return
        raise


def stored_file_of(code: FileCodes) -> StoredFile:
    """Adapter: project an ORM FileCodes row onto the storage-layer contract."""
    return StoredFile(
        file_path=code.file_path,
        uuid_file_name=code.uuid_file_name,
        code=code.code,
        prefix=code.prefix,
        suffix=code.suffix,
        text=code.text or "",
    )


async def get_stored_download(file_code, file_storage: FileStorageInterface | None = None) -> StoredDownload:
    if is_local_ref(file_code):
        return build_local_ref_download(file_code)
    storage = file_storage or storages[settings.file_storage]()
    return await storage.get_file_response(stored_file_of(file_code))


async def rollback_saved_file(
    storage: FileStorageInterface,
    file_path: str,
    uuid_file_name: str,
    *,
    context: str,
    upload_id: str | None = None,
) -> bool:
    """Best-effort delete of a stored file after a failed upload workflow.

    Returns True when the object was deleted (or already absent). Rollback
    failures are logged (with traceback) and swallowed so the original error
    propagates; callers that still have a persistent upload record must keep it
    so the expiry task can retry the deletion.
    """
    try:
        await delete_stored_object(
            storage, StoredFile(file_path=file_path, uuid_file_name=uuid_file_name)
        )
    except Exception:
        logger.warning(
            "%s：回滚删除已保存文件失败%s",
            context,
            f" upload_id={upload_id}" if upload_id else "",
            exc_info=True,
        )
        return False
    return True


async def validate_file_size(file: UploadFile, max_size: int) -> int:
    """Return the upload's size, rejecting anything above max_size."""
    size = file.size
    if size is None:
        # 无长度声明的上传（如 chunked 传输）：必须走底层文件对象拿末尾偏移。
        # 注意两层都不能用：UploadFile.seek 只接受单参数（TypeError）；
        # 底层 SpooledTemporaryFile.seek 是同步方法（不能 await）。
        file.file.seek(0, 2)
        size = file.file.tell()
        file.file.seek(0)
    if size > max_size:
        max_size_mb = max_size / (1024 * 1024)
        raise HTTPException(
            status_code=403, detail=f"大小超过限制,最大为{max_size_mb:.2f} MB"
        )
    return size


def chunk_reservation_ttl() -> int:
    ttl = max(1, int(getattr(settings, "chunk_expire_hours", 24))) * 3600
    return ttl


class FileUploadService:
    """统一的文件上传服务"""

    @staticmethod
    def _storage() -> FileStorageInterface:
        return storages[settings.file_storage]()

    @staticmethod
    async def generate_file_path(
        file_name: str, upload_id: str | None = None
    ) -> tuple[str, str, str, str, str]:
        """Delegates path generation to apps.base.utils.build_file_path."""
        return await build_file_path(file_name, upload_id or uuid.uuid4().hex)

    @staticmethod
    async def create_file_record(
        file_name: str,
        file_size: int,
        file_path: str,
        expire_value: int,
        expire_style: str,
        owner_id: int | None = None,
        **extra_fields,
    ) -> str:
        """统一创建FileCodes记录，返回code"""
        expired_at, expired_count, used_count, code = await get_expire_info(
            expire_value, expire_style
        )
        prefix, suffix = os.path.splitext(file_name)

        await FileCodes.create(
            code=code,
            prefix=prefix,
            suffix=suffix,
            uuid_file_name=file_name,
            file_path=file_path,
            size=file_size,
            expired_at=expired_at,
            expired_count=expired_count,
            used_count=used_count,
            owner_id=owner_id,
            **extra_fields,
        )
        return code

    @staticmethod
    async def create_text_share(
        text: str,
        expire_value: int,
        expire_style: str,
        owner_id: int | None = None,
        storage_limit: int = 0,
    ) -> str:
        """文本分享：配额预留 → 建分享记录 → 释放配额。"""
        text_size = len(text.encode("utf-8"))
        token = f"text:{uuid.uuid4().hex}"
        await reserve_storage(
            token,
            text_size,
            ttl_seconds=300,
            owner_id=owner_id,
            user_limit=storage_limit,
        )
        try:
            expired_at, expired_count, used_count, code = await get_expire_info(
                expire_value, expire_style
            )
            await FileCodes.create(
                code=code,
                text=text,
                expired_at=expired_at,
                expired_count=expired_count,
                used_count=used_count,
                size=text_size,
                prefix="Text",
                owner_id=owner_id,
            )
        finally:
            await release_storage(token)
        return code

    @staticmethod
    async def create_file_share(
        file: UploadFile,
        *,
        size: int,
        expire_value: int,
        expire_style: str,
        owner_id: int | None = None,
        storage_limit: int = 0,
    ) -> dict[str, str]:
        """文件分享：路径生成 → 配额预留 → 存储写入 → 建分享记录，失败回滚已存文件。"""
        path, suffix, prefix, uuid_file_name, save_path = (
            await FileUploadService.generate_file_path(file.filename or "")
        )
        token = f"file:{uuid.uuid4().hex}"
        await reserve_storage(
            token,
            size,
            ttl_seconds=3600,
            owner_id=owner_id,
            user_limit=storage_limit,
        )
        storage = FileUploadService._storage()
        record: FileCodes | None = None
        token_released = False
        code = ""
        try:
            expired_at, expired_count, used_count, code = await get_expire_info(
                expire_value, expire_style
            )
            # 写入前建立不可领取的占位记录（expired_count=0）：
            # - 未来过期时间让过期清理任务不会在保存过程中提前删掉它；
            # - expired_count=0 使取件/领取校验立即判定过期，无法提前访问；
            # - 占位记录本身计入 used 容量，因此建好后立即释放临时预留，
            #   避免同一文件同时计入 used 与 reserved 导致合法并发被误拒。
            placeholder_expiry = await get_now() + datetime.timedelta(hours=1)
            record = await FileCodes.create(
                code=code,
                prefix=prefix,
                suffix=suffix,
                uuid_file_name=uuid_file_name,
                file_path=path,
                size=size,
                expired_at=placeholder_expiry,
                expired_count=0,
                used_count=0,
                owner_id=owner_id,
            )
            await release_storage(token)
            token_released = True
            await storage.save_file(file.file, save_path, file.content_type)
            updated = await FileCodes.filter(id=record.id).update(
                expired_at=expired_at,
                expired_count=expired_count,
                used_count=used_count,
            )
            if not updated:
                # 保存期间占位记录被并发删除（例如管理员强制删除）：
                # 不能让已落盘文件脱离数据库追踪。先尽量删除成品；删除失败
                # 时重建一条立即过期的追踪记录交给过期清理任务继续重试。
                try:
                    await delete_stored_object(
                        storage,
                        StoredFile(file_path=path, uuid_file_name=uuid_file_name),
                    )
                except Exception:
                    logger.warning(
                        "分享上传：占位记录已删除且清理已存文件失败，重建追踪记录 file_path=%s uuid=%s",
                        path,
                        uuid_file_name,
                        exc_info=True,
                    )
                    try:
                        await FileCodes.create(
                            code=code,
                            prefix=prefix,
                            suffix=suffix,
                            uuid_file_name=uuid_file_name,
                            file_path=path,
                            size=size,
                            expired_at=await get_now(),
                            expired_count=0,
                            used_count=0,
                            owner_id=owner_id,
                        )
                    except Exception:
                        logger.error(
                            "分享上传：重建过期追踪记录失败 file_path=%s uuid=%s",
                            path,
                            uuid_file_name,
                            exc_info=True,
                        )
                record = None
                raise HTTPException(409, "分享记录已失效，上传已取消")
        except Exception:
            if record is not None:
                try:
                    await delete_stored_object(
                        storage,
                        StoredFile(file_path=path, uuid_file_name=uuid_file_name),
                    )
                except Exception:
                    logger.warning(
                        "分享上传：清理失败的已存文件失败，保留占位记录等待过期任务 file_path=%s uuid=%s",
                        path,
                        uuid_file_name,
                        exc_info=True,
                    )
                    try:
                        marked = await FileCodes.filter(id=record.id).update(
                            expired_at=await get_now(), expired_count=0
                        )
                    except Exception:
                        marked = 0
                        logger.warning(
                            "分享上传：标记占位记录过期失败 record_id=%s",
                            record.id,
                            exc_info=True,
                        )
                    if not marked:
                        # 占位记录在保存/回滚期间已被并发删除；重建一条立即
                        # 过期的追踪记录，防止残留文件失去清理依据。
                        try:
                            await FileCodes.create(
                                code=code,
                                prefix=prefix,
                                suffix=suffix,
                                uuid_file_name=uuid_file_name,
                                file_path=path,
                                size=size,
                                expired_at=await get_now(),
                                expired_count=0,
                                used_count=0,
                                owner_id=owner_id,
                            )
                        except Exception:
                            logger.error(
                                "分享上传：重建过期追踪记录失败 file_path=%s uuid=%s",
                                path,
                                uuid_file_name,
                                exc_info=True,
                            )
                else:
                    try:
                        await FileCodes.filter(id=record.id).delete()
                    except Exception:
                        logger.warning(
                            "分享上传：清理占位记录失败，交给过期任务处理 record_id=%s",
                            record.id,
                            exc_info=True,
                        )
            raise
        finally:
            if not token_released:
                await release_storage(token)
        # UploadFile.filename 类型为 str | None；路径生成已用 "" 兜底，
        # 响应处保持 str 以匹配 dict[str, str] 契约
        return {"code": code, "name": file.filename or ""}

    @staticmethod
    async def complete_chunked_upload(
        upload_id: str,
        chunk_info: UploadChunk,
        expire_value: int,
        expire_style: str,
        owner_id: int | None = None,
        storage_limit: int = 0,
    ) -> dict[str, str]:
        """分片合并：配额 → 完整性/大小校验 → 合并 → 建分享记录 → 清理分片。

        失败路径的配额释放与清理范围与原实现逐一对齐：
        完整性校验失败仅抛 400（预留由 TTL 兜底）；合并失败清理分片文件后抛 500。
        """
        if chunk_info.completed:
            raise HTTPException(409, "上传会话已完成，仅待清理")
        if _is_upload_cancelling(upload_id):
            raise HTTPException(409, "上传会话正在取消")
        if _has_active_chunk_uploads(upload_id):
            raise HTTPException(409, "分片正在写入，请稍后再完成上传")
        if not claim_chunk_completion(upload_id):
            raise HTTPException(409, "上传会话正在完成")
        try:
            return await FileUploadService._complete_chunked_upload_locked(
                upload_id,
                chunk_info,
                expire_value,
                expire_style,
                owner_id=owner_id,
                storage_limit=storage_limit,
            )
        finally:
            release_chunk_completion(upload_id)

    @staticmethod
    async def _complete_chunked_upload_locked(
        upload_id: str,
        chunk_info: UploadChunk,
        expire_value: int,
        expire_style: str,
        owner_id: int | None = None,
        storage_limit: int = 0,
    ) -> dict[str, str]:
        if chunk_info.completed:
            raise HTTPException(409, "上传会话已完成，仅待清理")
        storage = FileUploadService._storage()
        effective_owner = owner_id if owner_id is not None else chunk_info.owner_id
        await reserve_storage(
            f"chunk:{upload_id}",
            chunk_info.file_size,
            ttl_seconds=chunk_reservation_ttl(),
            owner_id=effective_owner,
            user_limit=storage_limit,
        )

        completed_chunks = await UploadChunk.filter(
            upload_id=upload_id, completed=True, chunk_index__gte=0
        ).all()
        if len(completed_chunks) != chunk_info.total_chunks or {
            int(r.chunk_index) for r in completed_chunks
        } != set(range(int(chunk_info.total_chunks))):
            raise HTTPException(400, "分片不完整")

        # 合并时存储层也会校验每片的字节数，包括升级前已上传的分片。
        # 按声明的实际文件大小校验，避免把尾片较小但未超限的文件误拒。
        if int(chunk_info.file_size) > settings.upload_size:
            save_path = chunk_info.save_path
            cleanup_succeeded = True
            if save_path:
                try:
                    await storage.clean_chunks(upload_id, save_path)
                except Exception:
                    cleanup_succeeded = False
                    logger.warning(
                        "分片超限中止：清理分片文件失败 upload_id=%s",
                        upload_id,
                        exc_info=True,
                    )
            if cleanup_succeeded:
                await UploadChunk.filter(upload_id=upload_id).delete()
                await release_storage(f"chunk:{upload_id}")
            max_size_mb = settings.upload_size / (1024 * 1024)
            raise HTTPException(
                403, f"实际上传大小超过限制，最大为 {max_size_mb:.2f} MB"
            )

        save_path = chunk_info.save_path
        path = os.path.dirname(save_path) if save_path else ""
        safe_file_name = os.path.basename(save_path) if save_path else ""
        prefix, suffix = os.path.splitext(safe_file_name)

        # 先校验有效期等参数，再抢占完成状态并合并；参数错误不应留下完成标记。
        expired_at, expired_count, used_count, code = await get_expire_info(
            expire_value, expire_style
        )

        # 在合并前原子抢占完成状态：并发的第二个完成请求在合并前就返回 409，
        # 避免两个请求同时写同一合并目标文件或争抢清理分片。
        claimed = await UploadChunk.filter(
            id=chunk_info.id, completed=False
        ).update(completed=True)
        if not claimed:
            raise HTTPException(409, "上传会话已完成，仅待清理")

        async def reset_completion_claim() -> None:
            try:
                await UploadChunk.filter(
                    id=chunk_info.id, completed=True
                ).update(completed=False)
            except Exception:
                logger.warning(
                    "分片合并失败：恢复会话未完成状态失败 upload_id=%s",
                    upload_id,
                    exc_info=True,
                )

        merged_created = False
        published = False
        try:
            records = {r.chunk_index: r for r in completed_chunks}
            _, file_hash = await storage.merge_chunks(
                upload_id,
                chunk_info.total_chunks,
                chunk_info.chunk_size,
                save_path,
                records,
            )
            merged_created = True
            # 存储后端能报告合并后大小时必须与声明值一致；逐片长度已在
            # merge_chunks 中校验，无法读取大小时以该契约作为保证。
            try:
                merged_size = await storage.get_file_size(save_path)
            except Exception:
                merged_size = None
                logger.warning(
                    "分片合并后读取文件大小失败 upload_id=%s",
                    upload_id,
                    exc_info=True,
                )
            if merged_size is not None and int(merged_size) != int(
                chunk_info.file_size
            ):
                try:
                    await delete_stored_object(
                        storage,
                        StoredFile(
                            file_path=path,
                            uuid_file_name=safe_file_name,
                        ),
                    )
                    merged_created = False
                except Exception:
                    logger.warning(
                        "分片大小不符后清理合并文件失败 upload_id=%s",
                        upload_id,
                        exc_info=True,
                    )
                raise ValueError(
                    f"合并文件大小与声明不符: 期望 {chunk_info.file_size}, 实际 {merged_size}"
                )
            # 发布记录；完成状态已在合并前独占抢占。
            async with in_transaction() as connection:
                if await FileCodes.filter(
                    upload_id=upload_id
                ).using_db(connection).exists():
                    raise HTTPException(409, "上传会话已完成，仅待清理")
                await FileCodes.create(
                    code=code,
                    file_hash=file_hash,  # 使用合并后计算的哈希
                    is_chunked=True,
                    upload_id=upload_id,
                    size=chunk_info.file_size,
                    expired_at=expired_at,
                    expired_count=expired_count,
                    used_count=used_count,
                    file_path=path,
                    uuid_file_name=safe_file_name,
                    prefix=prefix,
                    suffix=suffix,
                    owner_id=owner_id if owner_id is not None else chunk_info.owner_id,
                    using_db=connection,
                )
            # 事务提交成功后，成品归 FileCodes 所有；后续清理/释放预留的异常
            # 只能报告收尾失败，绝不能再按发布前回滚去删除已发布文件。
            published = True
            chunk_info.completed = True
            cleanup_failed = False
            chunks_cleaned = False
            try:
                await storage.clean_chunks(upload_id, save_path)
                chunks_cleaned = True
            except Exception:
                # 分享已创建：不把清理故障伪装成合并失败，保留会话供定时任务重试。
                logger.warning(
                    "分片合并完成：清理临时分片文件失败 upload_id=%s",
                    upload_id,
                    exc_info=True,
                )
            if chunks_cleaned:
                try:
                    await UploadChunk.filter(upload_id=upload_id).delete()
                except Exception:
                    logger.warning(
                        "分片合并完成：删除上传会话失败 upload_id=%s",
                        upload_id,
                        exc_info=True,
                    )
            try:
                await release_storage(f"chunk:{upload_id}")
            except Exception:
                cleanup_failed = True
                logger.warning(
                    "分片合并完成：释放分片预留失败 upload_id=%s",
                    upload_id,
                    exc_info=True,
                )
            if cleanup_failed:
                raise HTTPException(500, "分享已创建，但清理临时文件失败，请稍后重试")
            return {"code": code, "name": safe_file_name}
        except HTTPException:
            if not published and not await FileCodes.filter(
                upload_id=upload_id
            ).exists():
                if merged_created:
                    try:
                        await delete_stored_object(
                            storage,
                            StoredFile(
                                file_path=path, uuid_file_name=safe_file_name
                            ),
                        )
                        merged_created = False
                    except Exception:
                        logger.warning(
                            "分片发布失败：清理合并文件失败 upload_id=%s",
                            upload_id,
                            exc_info=True,
                        )
                await reset_completion_claim()
            raise
        except ValueError as e:
            if not published:
                if merged_created:
                    try:
                        await delete_stored_object(
                            storage,
                            StoredFile(
                                file_path=path, uuid_file_name=safe_file_name
                            ),
                        )
                        merged_created = False
                    except Exception:
                        logger.warning(
                            "分片合并失败：清理合并文件失败 upload_id=%s",
                            upload_id,
                            exc_info=True,
                        )
                await reset_completion_claim()
            raise HTTPException(400, str(e))
        except Exception as e:
            if published:
                logger.warning(
                    "分片合并完成：发布后收尾异常 upload_id=%s",
                    upload_id,
                    exc_info=True,
                )
                raise HTTPException(500, "分享已创建，但清理临时文件失败，请稍后重试")
            if merged_created:
                try:
                    await delete_stored_object(
                        storage,
                        StoredFile(file_path=path, uuid_file_name=safe_file_name),
                    )
                    merged_created = False
                except Exception:
                    logger.warning(
                        "分片合并失败：清理合并文件失败 upload_id=%s",
                        upload_id,
                        exc_info=True,
                    )
            await reset_completion_claim()
            # 合并失败时清理临时文件
            try:
                await storage.clean_chunks(upload_id, save_path)
            except Exception:
                logger.warning(
                    "分片合并失败：清理临时分片文件失败 upload_id=%s",
                    upload_id,
                    exc_info=True,
                )
            raise HTTPException(500, f"文件合并失败: {str(e)}")

    @staticmethod
    async def commit_proxy_upload(
        session: PresignUploadSession, file: UploadFile, storage_limit: int = 0
    ) -> str:
        """预签名代理上传：配额 → 大小/类型/一致性校验 → 转存 → 建记录 → 会话清理。

        校验失败不释放预留（与原实现一致，由 TTL 兜底）。
        """
        await reserve_storage(
            f"presign:{session.upload_id}",
            session.file_size,
            ttl_seconds=PRESIGN_SESSION_EXPIRES,
            owner_id=session.owner_id,
            user_limit=storage_limit,
        )

        file_size = await validate_file_size(file, settings.upload_size)
        await validate_upload_file(file)
        if int(file_size) != int(session.file_size):
            raise HTTPException(400, "文件大小与声明不符")

        storage = FileUploadService._storage()
        try:
            await storage.save_file(file.file, session.save_path, file.content_type)
        except Exception as e:
            cleaned = await rollback_saved_file(
                storage,
                os.path.dirname(session.save_path),
                os.path.basename(session.save_path),
                context="预签名代理上传：保存失败",
                upload_id=session.upload_id,
            )
            if not cleaned:
                session.mode = "direct"
                await session.save(update_fields=["mode"])
            raise HTTPException(500, f"文件保存失败: {str(e)}")

        try:
            code = await FileUploadService.create_file_record(
                session.file_name,
                file_size,
                os.path.dirname(session.save_path),
                session.expire_value,
                session.expire_style,
                owner_id=session.owner_id,
            )
        except Exception:
            cleaned = await rollback_saved_file(
                storage,
                os.path.dirname(session.save_path),
                os.path.basename(session.save_path),
                context="预签名代理上传：记录创建失败",
                upload_id=session.upload_id,
            )
            if not cleaned:
                # 回滚删除失败：转为 direct 模式，让过期清理任务按对象删除
                # 语义重试，并在成功前保留会话与容量预留。
                session.mode = "direct"
                await session.save(update_fields=["mode"])
            raise

        await session.delete()
        await release_storage(f"presign:{session.upload_id}")
        return code

    @staticmethod
    async def discard_presigned_upload(
        session: PresignUploadSession,
        storage: FileStorageInterface,
    ) -> bool:
        """Best-effort cleanup of a presigned session and its temporary object.

        Delete without a preceding existence probe: the probe is a HEAD, and a
        HEAD failure is exactly one reason this cleanup runs. Storage deletes
        are idempotent or raise; if deletion fails transiently the session and
        its quota reservation are kept so the expiry task can retry instead of
        leaving an untracked remote object behind.
        """
        try:
            await delete_stored_object(
                storage,
                StoredFile(
                    file_path=os.path.dirname(session.save_path),
                    uuid_file_name=os.path.basename(session.save_path),
                ),
            )
        except Exception:
            logger.warning(
                "预签名上传清理：删除临时文件失败 upload_id=%s",
                session.upload_id,
                exc_info=True,
            )
            return False
        try:
            await session.delete()
            await release_storage(f"presign:{session.upload_id}")
        except Exception:
            logger.warning(
                "预签名上传清理：删除会话记录失败 upload_id=%s",
                session.upload_id,
                exc_info=True,
            )
            return False
        return True

    @staticmethod
    async def confirm_direct_upload(
        session: PresignUploadSession, storage_limit: int = 0
    ) -> str:
        """预签名直传确认：配额 → 对象大小复核 → 建记录 → 会话清理。

        预留失败说明配额已耗尽，此时清理远端临时文件与会话后原样抛出。
        """
        storage = FileUploadService._storage()
        try:
            await reserve_storage(
                f"presign:{session.upload_id}",
                session.file_size,
                ttl_seconds=PRESIGN_SESSION_EXPIRES,
                owner_id=session.owner_id,
                user_limit=storage_limit,
            )
        except HTTPException:
            await FileUploadService.discard_presigned_upload(session, storage)
            raise

        if not await storage.file_exists(session.save_path):
            await FileUploadService.discard_presigned_upload(session, storage)
            raise HTTPException(404, "文件未上传或上传失败")

        # 客户端声明的大小不可信：直传完成后按对象真实大小复核全局上限。
        # 大小无法可靠取得时必须拒绝（fail closed），不能用声明值继续建分享。
        try:
            actual_size = await storage.get_file_size(session.save_path)
        except Exception:
            await FileUploadService.discard_presigned_upload(session, storage)
            logger.warning(
                "预签名确认：无法读取对象大小 upload_id=%s",
                session.upload_id,
                exc_info=True,
            )
            raise HTTPException(503, "无法确认上传对象大小，请稍后重试")
        if actual_size is None:
            await FileUploadService.discard_presigned_upload(session, storage)
            raise HTTPException(503, "无法确认上传对象大小，请稍后重试")
        if actual_size > settings.upload_size:
            await FileUploadService.discard_presigned_upload(session, storage)
            max_size_mb = settings.upload_size / (1024 * 1024)
            raise HTTPException(
                403, f"文件大小超过限制，最大为 {max_size_mb:.2f} MB"
            )
        if int(actual_size) != int(session.file_size):
            await FileUploadService.discard_presigned_upload(session, storage)
            raise HTTPException(400, "文件大小与声明不符")
        session.file_size = actual_size

        try:
            code = await FileUploadService.create_file_record(
                session.file_name,
                session.file_size,
                os.path.dirname(session.save_path),
                session.expire_value,
                session.expire_style,
                owner_id=session.owner_id,
            )
        except Exception:
            await rollback_saved_file(
                storage,
                os.path.dirname(session.save_path),
                os.path.basename(session.save_path),
                context="预签名确认：记录创建失败",
                upload_id=session.upload_id,
            )
            raise

        await session.delete()
        await release_storage(f"presign:{session.upload_id}")
        return code


def response_from_download(download: StoredDownload):
    """Build the starlette Response for a StoredDownload (view-layer duty)."""
    if download.path is not None:
        return FileResponse(
            download.path,
            media_type=download.media_type,
            headers=download.headers,
            filename=download.filename,
        )
    if download.content is not None:
        return Response(
            download.content, media_type=download.media_type, headers=download.headers
        )
    if download.stream_factory is None:
        # 数据契约要求三者至少其一；防御性 500 语义
        raise ValueError("StoredDownload 缺少可用的下载载荷")
    return StreamingResponse(
        download.stream_factory(),
        media_type=download.media_type,
        headers=download.headers,
        background=download.background,
    )
