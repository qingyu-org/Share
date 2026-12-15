import hashlib
import hmac
import os
import uuid
from datetime import timedelta
from urllib.parse import unquote

from typing import Optional, Tuple, Union

from fastapi import APIRouter, Form, Request, UploadFile, File, Depends, HTTPException
from pydantic import BaseModel, ValidationError
from starlette import status
from starlette.responses import Response
from tortoise.expressions import Case, F, Q, When

from apps.base.auth import share_required_login
from apps.base.accounts import (
    download_actor,
    enforce_download_quota,
    enforce_upload_quota,
    record_download,
    record_upload,
    release_download_quota,
    release_upload_quota,
    upload_storage_limit,
)
from apps.base.models import FileCodes, UploadChunk, PresignUploadSession
from apps.base import upload_state as _upload_state
from apps.base.upload_state import (
    _begin_chunk_upload,
    _claim_cancel_finalization,
    _clear_upload_cancelling,
    _end_chunk_upload,
    _has_active_chunk_uploads,
    _is_upload_cancelling,
    _mark_upload_cancelling,
    end_chunk_request,
    is_chunk_completion_active,
    try_begin_chunk_request,
)
from apps.base.quota import release_storage, reserve_storage
from apps.base.services import (
    PRESIGN_SESSION_EXPIRES,
    FileUploadService,
    delete_stored_object,
    get_stored_download,
    response_from_download,
    stored_file_of,
    validate_file_size,
)
from core.storage import StoredFile, build_attachment_headers
from core.logger import logger
from apps.base.schemas import (
    SelectFileModel,
    InitChunkUploadModel,
    CompleteUploadModel,
    PresignUploadInitRequest,
)
from apps.base.file_validation import validate_file_type, validate_upload_file, validate_header_bytes
from apps.base.utils import (
    ip_limit,
    get_chunk_file_path_name,
    validate_expire_style,
)
from apps.base.local_share import is_local_ref
from core.response import APIResponse
from core.settings import settings
from core.storage import storages, FileStorageInterface
from core.utils import (
    chunk_byte_count,
    get_file_url as get_proxy_file_url,
    get_select_token,
    get_now,
    sanitize_filename,
)

share_api = APIRouter(prefix="/share", tags=["分享"])


# ============ 公共服务层 ============


def normalize_share_code(code: str) -> str:
    return str(code or "").strip()


@share_api.post("/text/")
async def share_text(
    text: str = Form(...),
    expire_value: int = Form(default=1, gt=0),
    expire_style: str = Form(default="day"),
    ip: str = Depends(ip_limit["upload"]),
    actor: dict = Depends(share_required_login),
    request: Request = None,  # type: ignore[assignment]  # 直接调用测试时可为 None
):
    actor = actor if isinstance(actor, dict) else None
    validate_expire_style(expire_style)
    text_size = len(text.encode("utf-8"))
    # 文本与文件共用同一个全局单文件上限（upload_size，字节）。
    if text_size > settings.upload_size:
        max_size_mb = settings.upload_size / (1024 * 1024)
        raise HTTPException(
            status_code=403,
            detail=f"内容超过限制，最大为 {max_size_mb:.2f} MB",
        )

    reservation = await enforce_upload_quota(actor, text_size)
    try:
        code = await FileUploadService.create_text_share(
            text,
            expire_value,
            expire_style,
            owner_id=actor.get("user_id"),
            storage_limit=upload_storage_limit(actor),
        )
    except Exception:
        await release_upload_quota(reservation)
        raise
    await record_upload(
        actor,
        request=request,
        file_code=code,
        file_name="Text",
        size=text_size,
        file_type="text",
        quota_reservation=reservation,
    )
    ip_limit["upload"].add_ip(ip)
    return APIResponse(detail={"code": code})


@share_api.post("/file/")
async def share_file(
    expire_value: int = Form(default=1, gt=0),
    expire_style: str = Form(default="day"),
    file: UploadFile = File(...),
    ip: str = Depends(ip_limit["upload"]),
    actor: dict = Depends(share_required_login),
    request: Request = None,  # type: ignore[assignment]  # 直接调用测试时可为 None
):
    actor = actor if isinstance(actor, dict) else None
    file_size = await validate_file_size(file, settings.upload_size)
    await validate_upload_file(file)
    validate_expire_style(expire_style)
    reservation = await enforce_upload_quota(actor, file_size)
    try:
        detail = await FileUploadService.create_file_share(
            file,
            size=file_size,
            expire_value=expire_value,
            expire_style=expire_style,
            owner_id=actor.get("user_id"),
            storage_limit=upload_storage_limit(actor),
        )
    except Exception:
        await release_upload_quota(reservation)
        raise
    await record_upload(
        actor,
        request=request,
        file_code=detail["code"],
        file_name=detail["name"],
        size=file_size,
        file_type="file",
        quota_reservation=reservation,
    )
    ip_limit["upload"].add_ip(ip)
    return APIResponse(detail=detail)


async def get_code_file_by_code(
    code: str, check: bool = True
) -> Tuple[bool, Union[FileCodes, str]]:
    normalized_code = normalize_share_code(code)
    if not normalized_code:
        return False, "文件不存在"
    file_code = await FileCodes.filter(code=normalized_code).first()
    if not file_code:
        return False, "文件不存在"
    if await file_code.is_expired() and check:
        return False, "文件已过期"
    return True, file_code


async def consume_file_usage(file_code: FileCodes) -> bool:
    """原子校验分享状态并记录一次实际领取。"""
    now = await get_now()
    eligible = (
        Q(expired_count__gt=0)
        | Q(expired_count__lt=0, expired_at__gt=now)
        | Q(expired_count__lt=0, expired_at=None)
    )
    updated = await FileCodes.filter(Q(id=file_code.id) & eligible).update(
        expired_count=Case(
            When(expired_count__gt=0, then=F("expired_count") - 1),
            default=F("expired_count"),
        ),
        used_count=F("used_count") + 1,
    )
    if not updated:
        return False
    await file_code.refresh_from_db()
    if file_code.expired_count == 0:
        # 次数耗尽立即标记到期，保留过期清理任务的即时回收语义；这也让
        # 上传占位记录（expired_count=0 + 未来 expired_at）不会被提前清理。
        await FileCodes.filter(id=file_code.id, expired_count=0).update(
            expired_at=now
        )
    return True


def build_file_metadata(file_code: FileCodes) -> dict:
    is_text = file_code.text is not None
    remaining_downloads = (
        file_code.expired_count if file_code.expired_count > 0 else None
    )
    return {
        "code": file_code.code,
        "name": file_code.prefix + file_code.suffix,
        "size": file_code.size,
        "type": "text" if is_text else "file",
        "is_text": is_text,
        "created_at": file_code.created_at,
        "expired_at": file_code.expired_at,
        "expired_count": file_code.expired_count,
        "used_count": file_code.used_count,
        "remaining_downloads": remaining_downloads,
    }


async def build_select_detail(
    file_code: FileCodes, file_storage: FileStorageInterface
) -> dict:
    metadata = build_file_metadata(file_code)
    if file_code.text is not None:
        download_url = None
    elif file_code.expired_count >= 0 or is_local_ref(file_code):
        # 次数限制与 NAS 引用都必须走下载接口，避免直链绕过次数或打到错误存储。
        download_url = await get_proxy_file_url(file_code.code)
    else:
        download_url = await file_storage.get_file_url(stored_file_of(file_code))
    content = file_code.text if file_code.text is not None else None
    return {
        **metadata,
        "text": content if content is not None else download_url,
        "content": content,
        "download_url": download_url,
    }


@share_api.get("/metadata/")
async def get_file_metadata(code: str, ip: str = Depends(ip_limit["metadata"])):
    has, file_code = await get_code_file_by_code(code)
    if not has:
        ip_limit["metadata"].add_ip(ip)
        return APIResponse(code=404, detail=file_code)

    assert isinstance(file_code, FileCodes)
    ip_limit["metadata"].add_ip(ip)
    return APIResponse(detail=build_file_metadata(file_code))


@share_api.post("/metadata/")
async def post_file_metadata(
    data: SelectFileModel, ip: str = Depends(ip_limit["metadata"])
):
    has, file_code = await get_code_file_by_code(data.code)
    if not has:
        ip_limit["metadata"].add_ip(ip)
        return APIResponse(code=404, detail=file_code)

    assert isinstance(file_code, FileCodes)
    ip_limit["metadata"].add_ip(ip)
    return APIResponse(detail=build_file_metadata(file_code))




@share_api.get("/select/")
async def get_code_file(
    code: str,
    ip: str = Depends(ip_limit["error"]),
    actor: dict = Depends(download_actor),
    request: Request = None,  # type: ignore[assignment]  # 直接调用测试时可为 None
):
    actor = actor if isinstance(actor, dict) else None
    file_storage: FileStorageInterface = storages[settings.file_storage]()
    has, file_code = await get_code_file_by_code(code)
    if not has:
        ip_limit["error"].add_ip(ip)
        return APIResponse(code=404, detail=file_code)

    assert isinstance(file_code, FileCodes)
    size = (
        len(file_code.text.encode("utf-8"))
        if file_code.text is not None
        else int(file_code.size or 0)
    )
    reservation = await enforce_download_quota(actor, size)
    if file_code.text is not None:
        try:
            consumed = await consume_file_usage(file_code)
        except Exception:
            await release_download_quota(reservation)
            raise
        if not consumed:
            await release_download_quota(reservation)
            return APIResponse(code=404, detail="文件已过期")
        await record_download(
            actor,
            request=request,
            file_code=file_code.code,
            file_name=f"{file_code.prefix}{file_code.suffix}",
            size=size,
            file_type="text",
            quota_reservation=reservation,
        )
        filename = f"{file_code.prefix or 'Text'}{file_code.suffix or '.txt'}"
        return Response(
            content=file_code.text,
            media_type="text/plain",
            headers=build_attachment_headers(filename),
        )
    try:
        download = await get_stored_download(file_code, file_storage)
    except Exception:
        await release_download_quota(reservation)
        raise
    try:
        consumed = await consume_file_usage(file_code)
    except Exception:
        await release_download_quota(reservation)
        raise
    if not consumed:
        await release_download_quota(reservation)
        return APIResponse(code=404, detail="文件已过期")
    await record_download(
        actor,
        request=request,
        file_code=file_code.code,
        file_name=f"{file_code.prefix}{file_code.suffix}",
        size=size,
        file_type="file",
        quota_reservation=reservation,
    )
    return response_from_download(download)


@share_api.post("/select/")
async def select_file(
    data: SelectFileModel,
    ip: str = Depends(ip_limit["error"]),
    actor: dict = Depends(download_actor),
    request: Request = None,  # type: ignore[assignment]  # 直接调用测试时可为 None
):
    actor = actor if isinstance(actor, dict) else None
    file_storage: FileStorageInterface = storages[settings.file_storage]()
    has, file_code = await get_code_file_by_code(data.code)
    if not has:
        ip_limit["error"].add_ip(ip)
        return APIResponse(code=404, detail=file_code)

    assert isinstance(file_code, FileCodes)
    detail = await build_select_detail(file_code, file_storage)
    download_url = detail.get("download_url")
    consumes_on_download = isinstance(download_url, str) and download_url.startswith(
        "/share/download?"
    )
    if not consumes_on_download:
        size = (
            len(file_code.text.encode("utf-8"))
            if file_code.text is not None
            else int(file_code.size or 0)
        )
        reservation = await enforce_download_quota(actor, size)
        try:
            consumed = await consume_file_usage(file_code)
        except Exception:
            await release_download_quota(reservation)
            raise
        if not consumed:
            await release_download_quota(reservation)
            return APIResponse(code=404, detail="文件已过期")
        await record_download(
            actor,
            request=request,
            file_code=file_code.code,
            file_name=f"{file_code.prefix}{file_code.suffix}",
            size=size,
            file_type="text" if file_code.text is not None else "file",
            quota_reservation=reservation,
        )
        detail.update(build_file_metadata(file_code))
    return APIResponse(detail=detail)


@share_api.get("/download")
async def download_file(
    key: str,
    code: str,
    ip: str = Depends(ip_limit["error"]),
    actor: dict = Depends(download_actor),
    request: Request = None,  # type: ignore[assignment]  # 直接调用测试时可为 None
):
    actor = actor if isinstance(actor, dict) else None
    file_storage: FileStorageInterface = storages[settings.file_storage]()
    normalized_code = normalize_share_code(code)
    # 同时接受当前窗口与上一窗口 token，避免时间窗边界竞态导致偶发 403。
    # 逐个常量时间比较（hmac.compare_digest），避免 set 成员判断的时序侧信道。
    valid_keys = [
        await get_select_token(normalized_code, offset=0),
        await get_select_token(normalized_code, offset=1),
    ]
    if not any(
        hmac.compare_digest(key.encode(), candidate.encode())
        for candidate in valid_keys
    ):
        ip_limit["error"].add_ip(ip)
        raise HTTPException(status_code=403, detail="下载鉴权失败")
    has, file_code = await get_code_file_by_code(normalized_code)
    if not has:
        return APIResponse(code=404, detail=file_code)
    assert isinstance(file_code, FileCodes)
    size = (
        len(file_code.text.encode("utf-8"))
        if file_code.text is not None
        else int(file_code.size or 0)
    )
    reservation = await enforce_download_quota(actor, size)
    if file_code.text:
        try:
            consumed = await consume_file_usage(file_code)
        except Exception:
            await release_download_quota(reservation)
            raise
        if not consumed:
            await release_download_quota(reservation)
            return APIResponse(code=404, detail="文件已过期")
        await record_download(
            actor,
            request=request,
            file_code=file_code.code,
            file_name=f"{file_code.prefix}{file_code.suffix}",
            size=size,
            file_type="text",
            quota_reservation=reservation,
        )
        return APIResponse(detail=file_code.text)
    try:
        download = await get_stored_download(file_code, file_storage)
    except Exception:
        await release_download_quota(reservation)
        raise
    try:
        consumed = await consume_file_usage(file_code)
    except Exception:
        await release_download_quota(reservation)
        raise
    if not consumed:
        await release_download_quota(reservation)
        return APIResponse(code=404, detail="文件已过期")
    await record_download(
        actor,
        request=request,
        file_code=file_code.code,
        file_name=f"{file_code.prefix}{file_code.suffix}",
        size=size,
        file_type="file",
        quota_reservation=reservation,
    )
    return response_from_download(download)


chunk_api = APIRouter(prefix="/chunk", tags=["切片"])

# 进程内协调状态别名（供诊断与测试隔离清理）。
_ACTIVE_CHUNK_UPLOADS = _upload_state._ACTIVE_CHUNK_UPLOADS
_CANCELLING_UPLOADS = _upload_state._CANCELLING_UPLOADS
_FINALIZING_CANCELLED_UPLOADS = _upload_state._FINALIZING_CANCELLED_UPLOADS


async def _delete_unpublished_final_object(
    upload_id: str, save_path: str | None, storage
) -> bool:
    """取消未完成上传时清理可能已合并但尚未发布成品的对象。"""
    if not save_path:
        return True
    if await FileCodes.filter(upload_id=upload_id).exists():
        return True
    final_name = os.path.basename(save_path)
    if not final_name:
        return True
    try:
        await delete_stored_object(
            storage,
            StoredFile(
                file_path=os.path.dirname(save_path),
                uuid_file_name=final_name,
            ),
        )
    except Exception:
        logger.warning(
            "取消分片上传：清理未发布成品失败 upload_id=%s",
            upload_id,
            exc_info=True,
        )
        return False
    return True


async def _finalize_cancelled_upload(
    upload_id: str, save_path: str | None
) -> bool:
    """完成已取消上传的清理；任何存储清理失败都保留会话/预留供重试。"""
    storage = storages[settings.file_storage]()
    if not await _delete_unpublished_final_object(upload_id, save_path, storage):
        return False
    if save_path:
        try:
            await storage.clean_chunks(upload_id, save_path)
        except Exception:
            logger.warning(
                "取消分片上传：清理分片文件失败 upload_id=%s",
                upload_id,
                exc_info=True,
            )
            return False
    try:
        await UploadChunk.filter(upload_id=upload_id).delete()
    except Exception:
        logger.warning(
            "取消分片上传：删除上传会话失败 upload_id=%s",
            upload_id,
            exc_info=True,
        )
        return False
    _clear_upload_cancelling(upload_id)
    try:
        await release_storage(f"chunk:{upload_id}")
    except Exception:
        # 会话已删除后，过期清理任务会回收遗留预留，不再阻塞取消结果。
        logger.warning(
            "取消分片上传：释放容量预留失败 upload_id=%s",
            upload_id,
            exc_info=True,
        )
    return True


def _actor_owner_id(actor: dict | None) -> int | None:
    if not isinstance(actor, dict) or actor.get("is_guest"):
        return None
    return actor.get("user_id")


def _assert_upload_owner(owner_id: int | None, actor: dict | None) -> None:
    actual = None if owner_id is None else int(owner_id)
    if actual != _actor_owner_id(actor):
        raise HTTPException(403, "无权操作该上传会话")


async def _completed_share_for_upload(
    upload_id: str, actor: dict | None
) -> FileCodes | None:
    """已完成分片上传对应的分享记录（仅限同一上传者查询/重试）。"""
    existing = await FileCodes.filter(upload_id=upload_id).first()
    if existing is None:
        return None
    actual = None if existing.owner_id is None else int(existing.owner_id)
    if actual != _actor_owner_id(actor):
        return None
    return existing


def _completed_share_detail(existing: FileCodes) -> dict[str, str]:
    return {
        "code": existing.code,
        "name": existing.uuid_file_name
        or f"{existing.prefix or ''}{existing.suffix or ''}",
    }


async def parse_body_model(request: Request, model_class: type[BaseModel]):
    content_type = request.headers.get("content-type", "").lower()
    try:
        if "application/x-www-form-urlencoded" in content_type or "multipart/form-data" in content_type:
            payload = dict(await request.form())
        else:
            payload = await request.json()
        return model_class.model_validate(payload)
    except ValidationError as e:
        raise HTTPException(status_code=422, detail=e.errors())
    except Exception:
        raise HTTPException(status_code=400, detail="请求体格式错误")


async def parse_init_chunk_upload(request: Request) -> InitChunkUploadModel:
    return await parse_body_model(request, InitChunkUploadModel)


async def parse_complete_upload(request: Request) -> CompleteUploadModel:
    return await parse_body_model(request, CompleteUploadModel)


@chunk_api.post("/upload/init/")
async def init_chunk_upload(
    data: InitChunkUploadModel = Depends(parse_init_chunk_upload),
    actor: dict = Depends(share_required_login),
):
    actor = actor if isinstance(actor, dict) else None
    safe_file_name = await sanitize_filename(unquote(data.file_name or ""))
    validate_file_type(safe_file_name)
    if data.file_size <= 0 or data.chunk_size <= 0:
        raise HTTPException(status_code=400, detail="文件大小和分片大小必须大于 0")
    # 按声明的实际文件大小校验，尾片较小但总大小未超限时允许上传。
    if data.file_size > settings.upload_size:
        max_size_mb = settings.upload_size / (1024 * 1024)
        raise HTTPException(
            status_code=403, detail=f"文件大小超过限制，最大为 {max_size_mb:.2f} MB"
        )
    max_chunk_size = int(getattr(settings, "max_chunk_size", 0) or 0)
    if max_chunk_size > 0 and data.chunk_size > max_chunk_size:
        max_size_mb = max_chunk_size / (1024 * 1024)
        raise HTTPException(
            status_code=400,
            detail=f"分片大小超过限制，单个分片最大为 {max_size_mb:.2f} MB",
        )
    total_chunks = (data.file_size + data.chunk_size - 1) // data.chunk_size
    max_chunk_count = int(getattr(settings, "max_chunk_count", 0) or 0)
    if max_chunk_count > 0 and total_chunks > max_chunk_count:
        raise HTTPException(
            status_code=400,
            detail=(
                f"分片数量超过限制，单次上传最多 {max_chunk_count} 个分片，"
                "请增大分片大小"
            ),
        )

    owner_id = _actor_owner_id(actor)
    storage_limit = upload_storage_limit(actor)
    await enforce_upload_quota(actor, data.file_size, reserve=False)

    # 断点续传：检查是否存在相同文件、同一归属的未完成上传会话
    existing_session = await UploadChunk.filter(
        chunk_hash=data.file_hash,
        chunk_index=-1,
        completed=False,
        file_size=data.file_size,
        file_name=safe_file_name,
        owner_id=owner_id,
    ).first()

    if existing_session:
        if not existing_session.save_path:
            await UploadChunk.filter(upload_id=existing_session.upload_id).delete()
            await release_storage(f"chunk:{existing_session.upload_id}")
        else:
            await reserve_storage(
                f"chunk:{existing_session.upload_id}",
                existing_session.file_size,
                ttl_seconds=max(
                    1, int(getattr(settings, "chunk_expire_hours", 24))
                )
                * 3600,
                owner_id=owner_id,
                user_limit=storage_limit,
            )
            uploaded_chunks = await UploadChunk.filter(
                upload_id=existing_session.upload_id, completed=True, chunk_index__gte=0
            ).values_list("chunk_index", flat=True)
            return APIResponse(
                detail={
                    "existed": False,
                    "upload_id": existing_session.upload_id,
                    "chunk_size": existing_session.chunk_size,
                    "total_chunks": existing_session.total_chunks,
                    "uploaded_chunks": list(uploaded_chunks),
                }
            )

    # 创建新的上传会话
    upload_id = uuid.uuid4().hex
    reservation_token = f"chunk:{upload_id}"
    chunk_expire_seconds = max(1, int(getattr(settings, "chunk_expire_hours", 24))) * 3600
    await reserve_storage(
        reservation_token,
        data.file_size,
        ttl_seconds=chunk_expire_seconds,
        owner_id=owner_id,
        user_limit=storage_limit,
    )
    _, _, _, safe_file_name, save_path = await get_chunk_file_path_name(
        data.file_name, upload_id
    )
    try:
        await UploadChunk.create(
            upload_id=upload_id,
            chunk_index=-1,
            total_chunks=total_chunks,
            file_size=data.file_size,
            chunk_size=data.chunk_size,
            chunk_hash=data.file_hash,
            file_name=safe_file_name,
            save_path=save_path,
            owner_id=owner_id,
        )
    except Exception:
        await release_storage(reservation_token)
        raise
    return APIResponse(
        detail={
            "existed": False,
            "upload_id": upload_id,
            "chunk_size": data.chunk_size,
            "total_chunks": total_chunks,
            "uploaded_chunks": [],
        }
    )


@chunk_api.post("/upload/chunk/{upload_id}/{chunk_index}")
async def upload_chunk(
    upload_id: str,
    chunk_index: int,
    chunk: UploadFile = File(...),
    actor: dict = Depends(share_required_login),
):
    actor = actor if isinstance(actor, dict) else None
    # 获取上传会话信息
    chunk_info = await UploadChunk.filter(upload_id=upload_id, chunk_index=-1).first()
    if not chunk_info:
        raise HTTPException(status.HTTP_404_NOT_FOUND, detail="上传会话不存在")
    _assert_upload_owner(chunk_info.owner_id, actor)
    if chunk_info.completed:
        raise HTTPException(409, "上传会话已完成，仅待清理")
    if _is_upload_cancelling(upload_id):
        raise HTTPException(409, "上传会话正在取消")
    if is_chunk_completion_active(upload_id):
        raise HTTPException(409, "上传正在完成合并，请稍后再试")
    save_path = chunk_info.save_path
    _begin_chunk_upload(upload_id)
    try:
        return await _process_upload_chunk(
            upload_id, chunk_index, chunk, actor, chunk_info
        )
    finally:
        _end_chunk_upload(upload_id)
        if (
            _is_upload_cancelling(upload_id)
            and not _has_active_chunk_uploads(upload_id)
            and _claim_cancel_finalization(upload_id)
        ):
            try:
                await _finalize_cancelled_upload(upload_id, save_path)
            finally:
                _FINALIZING_CANCELLED_UPLOADS.discard(upload_id)


_CHUNK_STREAM_BLOCK_SIZE = 256 * 1024


async def _hash_upload_chunk_stream(
    chunk: UploadFile,
    chunk_info: UploadChunk,
    chunk_index: int,
    expected_size: int,
) -> str:
    """分块读取上传分片，校验长度与文件头并计算 SHA-256，不保留整片数据。"""
    hasher = hashlib.sha256()
    total = 0
    header = b""
    while total <= expected_size:
        remaining = expected_size + 1 - total
        block = await chunk.read(min(_CHUNK_STREAM_BLOCK_SIZE, remaining))
        if not block:
            break
        if not header:
            header = block[:64]
        hasher.update(block)
        total += len(block)
        if total > expected_size:
            break
    if total != expected_size:
        raise HTTPException(
            status.HTTP_400_BAD_REQUEST,
            detail=(
                f"分片大小不符: 分片{chunk_index} 预期 {expected_size} 字节，"
                f"实际 {total} 字节"
            ),
        )
    if chunk_index == 0:
        validate_header_bytes(chunk_info.file_name, None, header)
    return hasher.hexdigest()


async def _process_upload_chunk(
    upload_id: str,
    chunk_index: int,
    chunk: UploadFile,
    actor: dict | None,
    chunk_info: UploadChunk,
) -> APIResponse:
    await reserve_storage(
        f"chunk:{upload_id}",
        chunk_info.file_size,
        ttl_seconds=max(1, int(getattr(settings, "chunk_expire_hours", 24))) * 3600,
        owner_id=chunk_info.owner_id,
        user_limit=upload_storage_limit(actor),
    )

    # 检查分片索引有效性
    if chunk_index < 0 or chunk_index >= chunk_info.total_chunks:
        raise HTTPException(status.HTTP_400_BAD_REQUEST, detail="无效的分片索引")
    if int(chunk_info.file_size) > settings.upload_size:
        max_size_mb = settings.upload_size / (1024 * 1024)
        raise HTTPException(
            status.HTTP_403_FORBIDDEN,
            detail=f"文件大小超过限制，最大为 {max_size_mb:.2f} MB",
        )
    max_chunk_size = int(getattr(settings, "max_chunk_size", 0) or 0)
    if max_chunk_size > 0 and int(chunk_info.chunk_size) > max_chunk_size:
        max_size_mb = max_chunk_size / (1024 * 1024)
        raise HTTPException(
            status.HTTP_400_BAD_REQUEST,
            detail=f"分片大小超过限制，单个分片最大为 {max_size_mb:.2f} MB",
        )

    # 检查是否已上传（支持断点续传）
    existing_chunk = await UploadChunk.filter(
        upload_id=upload_id, chunk_index=chunk_index, completed=True
    ).first()
    if existing_chunk:
        return APIResponse(
            detail={"chunk_hash": existing_chunk.chunk_hash, "skipped": True}
        )

    expected_size = chunk_byte_count(chunk_info.file_size, chunk_info.chunk_size, chunk_index)
    save_path = chunk_info.save_path
    storage = storages[settings.file_storage]()

    # 全局活跃分片请求上限：读取、校验、写入分片期间占一个名额，避免并发
    # 请求同时把多个大分片留在内存里。0 表示不限制。
    max_concurrent = int(
        getattr(settings, "max_concurrent_chunk_uploads", 4) or 0
    )
    if not try_begin_chunk_request(max_concurrent):
        raise HTTPException(
            status.HTTP_503_SERVICE_UNAVAILABLE,
            detail={
                "code": "CHUNK_UPLOAD_BUSY",
                "message": "服务器分片上传并发已满，请稍后点击“继续上传”",
            },
        )
    try:
        can_stream = (
            callable(getattr(storage, "save_chunk_stream", None))
            and callable(getattr(chunk, "seek", None))
            and hasattr(chunk, "file")
        )
        if can_stream:
            # 流式校验 + 落盘：本地/WebDAV 不将整片分片放入内存。
            chunk_hash = await _hash_upload_chunk_stream(
                chunk, chunk_info, chunk_index, expected_size
            )
            try:
                await chunk.seek(0)
                await storage.save_chunk_stream(
                    upload_id,
                    chunk_index,
                    chunk.file,
                    expected_size,
                    chunk_hash,
                    save_path,
                )
            except Exception as e:
                raise HTTPException(
                    status.HTTP_500_INTERNAL_SERVER_ERROR,
                    detail=f"分片保存失败: {str(e)}",
                )
        else:
            # 兼容不支持流式接口的存储后端/测试替身。
            chunk_data = await chunk.read(expected_size + 1)
            chunk_size = len(chunk_data)
            if chunk_size != expected_size:
                raise HTTPException(
                    status.HTTP_400_BAD_REQUEST,
                    detail=(
                        f"分片大小不符: 分片{chunk_index} 预期 {expected_size} 字节，"
                        f"实际 {chunk_size} 字节"
                    ),
                )
            if chunk_index == 0:
                validate_header_bytes(chunk_info.file_name, None, chunk_data[:64])
            chunk_hash = hashlib.sha256(chunk_data).hexdigest()
            try:
                await storage.save_chunk(
                    upload_id, chunk_index, chunk_data, chunk_hash, save_path
                )
            except Exception as e:
                raise HTTPException(
                    status.HTTP_500_INTERNAL_SERVER_ERROR,
                    detail=f"分片保存失败: {str(e)}",
                )
    finally:
        end_chunk_request()

    async def discard_saved_chunk() -> None:
        await UploadChunk.filter(
            upload_id=upload_id, chunk_index=chunk_index
        ).delete()
        try:
            await storage.clean_chunks(upload_id, save_path)
        except Exception:
            logger.warning(
                "取消/完成竞态：清理迟到分片文件失败 upload_id=%s",
                upload_id,
                exc_info=True,
            )

    # save_chunk 是异步 I/O；期间会话可能已被取消或开始合并。写入后必须
    # 重新核对主会话，避免把分片记录写回已删除/已终止的会话。
    fresh_session = await UploadChunk.filter(
        upload_id=upload_id, chunk_index=-1
    ).first()
    if not fresh_session or _is_upload_cancelling(upload_id):
        await discard_saved_chunk()
        raise HTTPException(409, "上传会话已取消或已完成")
    if fresh_session.completed:
        raise HTTPException(409, "上传会话已完成，仅待清理")

    # 更新或创建分片记录（保存成功后再记录）
    await UploadChunk.update_or_create(
        upload_id=upload_id,
        chunk_index=chunk_index,
        defaults={
            "chunk_hash": chunk_hash,
            "completed": True,
            "file_size": chunk_info.file_size,
            "total_chunks": chunk_info.total_chunks,
            "chunk_size": chunk_info.chunk_size,
            "file_name": chunk_info.file_name,
            "save_path": chunk_info.save_path,
        },
    )
    final_session = await UploadChunk.filter(
        upload_id=upload_id, chunk_index=-1
    ).first()
    if not final_session or _is_upload_cancelling(upload_id):
        await discard_saved_chunk()
        raise HTTPException(409, "上传会话已取消或已完成")
    if final_session.completed:
        # 合并在更新记录期间启动/完成：删除刚写入的分片记录，文件交给
        # 合并流程或会话清理任务处理，不能在合并读取分片时清理整个目录。
        await UploadChunk.filter(
            upload_id=upload_id, chunk_index=chunk_index
        ).delete()
        raise HTTPException(409, "上传会话已完成，仅待清理")
    return APIResponse(detail={"chunk_hash": chunk_hash})


@chunk_api.delete("/upload/{upload_id}")
async def cancel_upload(upload_id: str, actor: dict = Depends(share_required_login)):
    """取消上传并清理临时文件"""
    chunk_info = await UploadChunk.filter(upload_id=upload_id, chunk_index=-1).first()
    if not chunk_info:
        raise HTTPException(status.HTTP_404_NOT_FOUND, detail="上传会话不存在")
    _assert_upload_owner(chunk_info.owner_id, actor)
    if chunk_info.completed:
        raise HTTPException(409, "上传会话已完成，仅待清理")
    if is_chunk_completion_active(upload_id):
        raise HTTPException(409, "上传正在完成，无法取消")

    _mark_upload_cancelling(upload_id)
    fresh_session = await UploadChunk.filter(
        upload_id=upload_id, chunk_index=-1
    ).first()
    if fresh_session is None:
        _clear_upload_cancelling(upload_id)
        raise HTTPException(status.HTTP_404_NOT_FOUND, detail="上传会话不存在")
    if fresh_session.completed:
        _clear_upload_cancelling(upload_id)
        raise HTTPException(409, "上传会话已完成，仅待清理")
    save_path = fresh_session.save_path
    storage = storages[settings.file_storage]()

    if _has_active_chunk_uploads(upload_id):
        # 仍有分片正在写入：先尽力清理当前文件，但保留会话/预留与取消标记，
        # 由迟到请求结束后的 finally 完成最终收尾；失败时仍可重试取消或由
        # 过期会话清理任务继续追踪。
        if not await _delete_unpublished_final_object(
            upload_id, save_path, storage
        ):
            raise HTTPException(503, "分片清理失败，请稍后重试")
        if save_path:
            try:
                await storage.clean_chunks(upload_id, save_path)
            except Exception:
                logger.warning(
                    "取消分片上传：清理分片文件失败 upload_id=%s",
                    upload_id,
                    exc_info=True,
                )
                raise HTTPException(503, "分片清理失败，请稍后重试")
        return APIResponse(detail={"message": "上传正在取消，迟到分片将自动清理"})

    if not _claim_cancel_finalization(upload_id):
        return APIResponse(detail={"message": "上传正在取消"})
    try:
        finalized = await _finalize_cancelled_upload(upload_id, save_path)
    finally:
        _FINALIZING_CANCELLED_UPLOADS.discard(upload_id)
    if not finalized:
        raise HTTPException(503, "分片清理失败，请稍后重试")
    return APIResponse(detail={"message": "上传已取消"})


@chunk_api.get("/upload/status/{upload_id}")
async def get_upload_status(
    upload_id: str, actor: dict = Depends(share_required_login)
):
    """获取上传状态；已完成并清理会话的上传仍可用 upload_id 找回分享结果。"""
    actor = actor if isinstance(actor, dict) else None
    chunk_info = await UploadChunk.filter(upload_id=upload_id, chunk_index=-1).first()
    if not chunk_info:
        existing = await _completed_share_for_upload(upload_id, actor)
        if existing:
            completed_share = _completed_share_detail(existing)
            return APIResponse(
                detail={
                    "upload_id": upload_id,
                    "file_name": completed_share["name"],
                    "file_size": int(existing.size or 0),
                    "chunk_size": 0,
                    "total_chunks": 0,
                    "uploaded_chunks": [],
                    "progress": 100,
                    "completed": True,
                    "share_code": completed_share["code"],
                    "share_name": completed_share["name"],
                }
            )
        raise HTTPException(status.HTTP_404_NOT_FOUND, detail="上传会话不存在")
    _assert_upload_owner(chunk_info.owner_id, actor)

    # 获取已上传的分片列表
    uploaded_chunks = await UploadChunk.filter(
        upload_id=upload_id, completed=True, chunk_index__gte=0
    ).values_list("chunk_index", flat=True)
    detail: dict[str, object] = {
        "upload_id": upload_id,
        "file_name": chunk_info.file_name,
        "file_size": chunk_info.file_size,
        "chunk_size": chunk_info.chunk_size,
        "total_chunks": chunk_info.total_chunks,
        "uploaded_chunks": list(uploaded_chunks),
        "progress": len(uploaded_chunks) / chunk_info.total_chunks * 100,
        "completed": bool(chunk_info.completed),
    }
    if chunk_info.completed:
        existing = await _completed_share_for_upload(upload_id, actor)
        if existing:
            completed_detail = _completed_share_detail(existing)
            detail["share_code"] = completed_detail["code"]
            detail["share_name"] = completed_detail["name"]
    return APIResponse(detail=detail)


@chunk_api.post("/upload/complete/{upload_id}")
async def complete_upload(
    upload_id: str,
    data: CompleteUploadModel = Depends(parse_complete_upload),
    ip: str = Depends(ip_limit["upload"]),
    actor: dict = Depends(share_required_login),
    request: Request = None,  # type: ignore[assignment]  # 直接调用测试时可为 None
):
    actor = actor if isinstance(actor, dict) else None
    # 获取上传基本信息
    chunk_info = await UploadChunk.filter(upload_id=upload_id, chunk_index=-1).first()
    if not chunk_info:
        raise HTTPException(status.HTTP_404_NOT_FOUND, detail="上传会话不存在")
    _assert_upload_owner(chunk_info.owner_id, actor)
    if chunk_info.completed:
        raise HTTPException(409, "上传会话已完成，仅待清理")
    if _is_upload_cancelling(upload_id):
        raise HTTPException(409, "上传会话正在取消")
    validate_expire_style(data.expire_style)
    reservation = await enforce_upload_quota(actor, chunk_info.file_size)
    try:
        detail = await FileUploadService.complete_chunked_upload(
            upload_id,
            chunk_info,
            data.expire_value,
            data.expire_style,
            owner_id=_actor_owner_id(actor),
            storage_limit=upload_storage_limit(actor),
        )
    except Exception:
        await release_upload_quota(reservation)
        raise
    await record_upload(
        actor,
        request=request,
        file_code=detail["code"],
        file_name=detail["name"],
        size=chunk_info.file_size,
        file_type="file",
        quota_reservation=reservation,
    )
    ip_limit["upload"].add_ip(ip)
    return APIResponse(detail=detail)


# ============ 预签名上传API ============
presign_api = APIRouter(prefix="/presign", tags=["预签名上传"])


def build_proxy_upload_urls(upload_id: str) -> dict:
    proxy_upload_url = f"/presign/upload/proxy/{upload_id}"
    return {
        "proxy_upload_url": proxy_upload_url,
        "legacy_proxy_upload_url": f"/api{proxy_upload_url}",
    }


async def _get_valid_session(
    upload_id: str, expected_mode: Optional[str] = None
) -> PresignUploadSession:
    """获取并验证会话"""
    session = await PresignUploadSession.filter(upload_id=upload_id).first()
    if not session:
        raise HTTPException(404, "上传会话不存在")
    if await session.is_expired():
        if session.mode == "direct":
            storage = storages[settings.file_storage]()
            try:
                await delete_stored_object(
                    storage,
                    StoredFile(
                        file_path=os.path.dirname(session.save_path),
                        uuid_file_name=os.path.basename(session.save_path),
                    ),
                )
            except Exception:
                # 清理失败保留会话与预留，交给过期清理任务重试。
                logger.warning(
                    "清理过期预签名临时文件失败 upload_id=%s",
                    upload_id,
                    exc_info=True,
                )
                raise HTTPException(404, "上传会话已过期")
        await session.delete()
        await release_storage(f"presign:{upload_id}")
        raise HTTPException(404, "上传会话已过期")
    if expected_mode and session.mode != expected_mode:
        raise HTTPException(400, f"此会话不支持{expected_mode}模式")
    return session


@presign_api.post("/upload/init")
async def presign_upload_init(
    data: PresignUploadInitRequest,
    ip: str = Depends(ip_limit["upload"]),
    actor: dict = Depends(share_required_login),
):
    """初始化预签名上传，S3返回直传URL，其他存储返回代理URL"""
    actor = actor if isinstance(actor, dict) else None
    validate_file_type(data.file_name)
    if data.file_size > settings.upload_size:
        raise HTTPException(
            403,
            f"文件大小超过限制，最大为 {settings.upload_size / (1024 * 1024):.2f} MB",
        )
    validate_expire_style(data.expire_style)
    await enforce_upload_quota(actor, data.file_size, reserve=False)

    upload_id = uuid.uuid4().hex
    reservation_token = f"presign:{upload_id}"
    owner_id = _actor_owner_id(actor)
    await reserve_storage(
        reservation_token,
        data.file_size,
        ttl_seconds=PRESIGN_SESSION_EXPIRES,
        owner_id=owner_id,
        user_limit=upload_storage_limit(actor),
    )
    try:
        path, _, _, filename, save_path = await FileUploadService.generate_file_path(
            data.file_name, upload_id
        )
        storage: FileStorageInterface = storages[settings.file_storage]()
        presigned_url = await storage.generate_presigned_upload_url(
            save_path, PRESIGN_SESSION_EXPIRES
        )
        mode = "direct" if presigned_url else "proxy"
        proxy_urls = build_proxy_upload_urls(upload_id)
        upload_url = presigned_url or proxy_urls["proxy_upload_url"]
        await PresignUploadSession.create(
            upload_id=upload_id,
            file_name=filename,
            file_size=data.file_size,
            save_path=save_path,
            mode=mode,
            owner_id=owner_id,
            expire_value=data.expire_value,
            expire_style=data.expire_style,
            expires_at=await get_now() + timedelta(seconds=PRESIGN_SESSION_EXPIRES),
        )
    except Exception:
        await release_storage(reservation_token)
        raise

    ip_limit["upload"].add_ip(ip)
    detail = {
        "upload_id": upload_id,
        "upload_url": upload_url,
        "mode": mode,
        "expires_in": PRESIGN_SESSION_EXPIRES,
    }
    if mode == "proxy":
        detail.update(proxy_urls)

    return APIResponse(
        detail=detail
    )


@presign_api.put("/upload/proxy/{upload_id}")
async def presign_upload_proxy(
    upload_id: str,
    file: UploadFile = File(...),
    ip: str = Depends(ip_limit["upload"]),
    actor: dict = Depends(share_required_login),
    request: Request = None,  # type: ignore[assignment]  # 直接调用测试时可为 None
):
    """代理模式上传，服务器转存到存储后端"""
    actor = actor if isinstance(actor, dict) else None
    session = await _get_valid_session(upload_id, expected_mode="proxy")
    _assert_upload_owner(session.owner_id, actor)
    reservation = await enforce_upload_quota(actor, session.file_size)
    try:
        code = await FileUploadService.commit_proxy_upload(
            session, file, storage_limit=upload_storage_limit(actor)
        )
    except Exception:
        await release_upload_quota(reservation)
        raise
    await record_upload(
        actor,
        request=request,
        file_code=code,
        file_name=session.file_name,
        size=session.file_size,
        file_type="file",
        quota_reservation=reservation,
    )
    ip_limit["upload"].add_ip(ip)
    return APIResponse(detail={"code": code, "name": session.file_name})


@presign_api.post("/upload/confirm/{upload_id}")
async def presign_upload_confirm(
    upload_id: str,
    ip: str = Depends(ip_limit["upload"]),
    actor: dict = Depends(share_required_login),
    request: Request = None,  # type: ignore[assignment]  # 直接调用测试时可为 None
):
    """直传确认，客户端完成S3直传后调用获取分享码"""
    actor = actor if isinstance(actor, dict) else None
    session = await _get_valid_session(upload_id, expected_mode="direct")
    _assert_upload_owner(session.owner_id, actor)
    reservation = await enforce_upload_quota(actor, session.file_size)
    try:
        code = await FileUploadService.confirm_direct_upload(
            session, storage_limit=upload_storage_limit(actor)
        )
    except Exception:
        await release_upload_quota(reservation)
        raise
    await record_upload(
        actor,
        request=request,
        file_code=code,
        file_name=session.file_name,
        size=session.file_size,
        file_type="file",
        quota_reservation=reservation,
    )
    ip_limit["upload"].add_ip(ip)
    return APIResponse(detail={"code": code, "name": session.file_name})


@presign_api.get("/upload/status/{upload_id}")
async def presign_upload_status(
    upload_id: str, actor: dict = Depends(share_required_login)
):
    """查询上传会话状态"""
    session = await PresignUploadSession.filter(upload_id=upload_id).first()
    if not session:
        raise HTTPException(404, "上传会话不存在")
    _assert_upload_owner(session.owner_id, actor)

    return APIResponse(
        detail={
            "upload_id": session.upload_id,
            "file_name": session.file_name,
            "file_size": session.file_size,
            "mode": session.mode,
            "created_at": session.created_at.isoformat(),
            "expires_at": session.expires_at.isoformat(),
            "is_expired": await session.is_expired(),
        }
    )


@presign_api.delete("/upload/{upload_id}")
async def presign_upload_cancel(
    upload_id: str, actor: dict = Depends(share_required_login)
):
    """取消上传会话"""
    session = await PresignUploadSession.filter(upload_id=upload_id).first()
    if not session:
        raise HTTPException(404, "上传会话不存在")
    _assert_upload_owner(session.owner_id, actor)

    if session.mode == "direct":
        storage: FileStorageInterface = storages[settings.file_storage]()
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
                "取消预签名会话：清理临时文件失败 upload_id=%s",
                upload_id,
                exc_info=True,
            )
            raise HTTPException(503, "临时文件清理失败，请稍后重试")

    await session.delete()
    await release_storage(f"presign:{upload_id}")
    return APIResponse(detail={"message": "上传会话已取消"})
