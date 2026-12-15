"""进程内分片上传取消/完成协调状态（单进程 SQLite 部署）。

取消、迟到分片收尾与完成合并通过这里的同步标记互斥：取消与完成在最后一个
异步点之后同步抢占状态，失败时保留会话/预留供重试，避免误删已发布成品。
"""
import time

# 正在取消/清理失败的分片会话：阻止已在途的分片请求在取消后重新写出无主记录。
_CANCELLING_UPLOADS: dict[str, float] = {}
_CANCEL_MARKER_TTL_SECONDS = 24 * 3600


def _prune_cancelling_uploads() -> None:
    now = time.monotonic()
    stale = [
        upload_id
        for upload_id, marked_at in _CANCELLING_UPLOADS.items()
        if now - marked_at > _CANCEL_MARKER_TTL_SECONDS
    ]
    for upload_id in stale:
        _CANCELLING_UPLOADS.pop(upload_id, None)


def _mark_upload_cancelling(upload_id: str) -> None:
    _prune_cancelling_uploads()
    _CANCELLING_UPLOADS[upload_id] = time.monotonic()


def _is_upload_cancelling(upload_id: str) -> bool:
    _prune_cancelling_uploads()
    return upload_id in _CANCELLING_UPLOADS


def _clear_upload_cancelling(upload_id: str) -> None:
    _CANCELLING_UPLOADS.pop(upload_id, None)


# 进行中的分片保存计数与取消收尾所有权：取消请求返回后，迟到写入会在
# upload_chunk 的 finally 中继续完成取消收尾，失败则保留会话/预留供重试。
_ACTIVE_CHUNK_UPLOADS: dict[str, int] = {}
_FINALIZING_CANCELLED_UPLOADS: set[str] = set()
_ACTIVE_CHUNK_COMPLETIONS: set[str] = set()


def _begin_chunk_upload(upload_id: str) -> None:
    _ACTIVE_CHUNK_UPLOADS[upload_id] = (
        _ACTIVE_CHUNK_UPLOADS.get(upload_id, 0) + 1
    )


def _end_chunk_upload(upload_id: str) -> None:
    remaining = _ACTIVE_CHUNK_UPLOADS.get(upload_id, 0) - 1
    if remaining > 0:
        _ACTIVE_CHUNK_UPLOADS[upload_id] = remaining
    else:
        _ACTIVE_CHUNK_UPLOADS.pop(upload_id, None)


def _has_active_chunk_uploads(upload_id: str) -> bool:
    return _ACTIVE_CHUNK_UPLOADS.get(upload_id, 0) > 0


def _claim_cancel_finalization(upload_id: str) -> bool:
    if upload_id in _FINALIZING_CANCELLED_UPLOADS:
        return False
    _FINALIZING_CANCELLED_UPLOADS.add(upload_id)
    return True


def is_chunk_completion_active(upload_id: str) -> bool:
    return upload_id in _ACTIVE_CHUNK_COMPLETIONS


def claim_chunk_completion(upload_id: str) -> bool:
    if upload_id in _ACTIVE_CHUNK_COMPLETIONS:
        return False
    _ACTIVE_CHUNK_COMPLETIONS.add(upload_id)
    return True


def release_chunk_completion(upload_id: str) -> None:
    _ACTIVE_CHUNK_COMPLETIONS.discard(upload_id)


# 全局活跃分片请求上限：每个请求在读取/校验/写入分片期间占用一个名额，
# 单进程部署下据此限制同时驻留内存的分片数量（0 表示不限制）。同步计数，
# 不绑定事件循环，便于测试中跨事件循环复用。
_ACTIVE_CHUNK_REQUESTS = 0


def try_begin_chunk_request(limit: int = 0) -> bool:
    global _ACTIVE_CHUNK_REQUESTS
    if limit > 0 and _ACTIVE_CHUNK_REQUESTS >= limit:
        return False
    _ACTIVE_CHUNK_REQUESTS += 1
    return True


def end_chunk_request() -> None:
    global _ACTIVE_CHUNK_REQUESTS
    if _ACTIVE_CHUNK_REQUESTS > 0:
        _ACTIVE_CHUNK_REQUESTS -= 1


def active_chunk_request_count() -> int:
    return _ACTIVE_CHUNK_REQUESTS
