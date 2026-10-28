"""IP 归属地查询（ip2region v2 xdb，零第三方依赖）。

xdb 是 ip2region 官方二进制格式：256 字节头 + 256*256*8 字节向量索引 +
14 字节段索引 + 数据段。这里实现只读内存搜索，单次查询是纯 Python 位运算，
对上传/下载热路径的开销可以忽略。

数据库文件默认放在 ``data/ip2region.xdb``：
- 管理员可在后台手动触发下载；
- ``ip2region_auto_download=1`` 时，启动后台任务会尝试自动下载；
- 文件缺失/损坏时查询返回空字符串，业务不受影响。
"""
from __future__ import annotations

import asyncio
import os
import tempfile
import threading
from ipaddress import IPv4Address, ip_address
from pathlib import Path
from typing import Optional

from core.logger import logger
from core.settings import data_root, settings

HEADER_INFO_LENGTH = 256
VECTOR_INDEX_COLS = 256
VECTOR_INDEX_ROWS = 256
VECTOR_INDEX_SIZE = 8
SEGMENT_INDEX_SIZE = 14
MIN_XDB_SIZE = HEADER_INFO_LENGTH + VECTOR_INDEX_COLS * VECTOR_INDEX_ROWS * VECTOR_INDEX_SIZE

DEFAULT_XDB_MIRRORS = (
    "https://cdn.jsdelivr.net/gh/lionsoul2014/ip2region@master/data/ip2region_v4.xdb",
    "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v4.xdb",
)


def xdb_path() -> Path:
    configured = str(getattr(settings, "ip2region_xdb_path", "") or "").strip()
    if configured:
        path = Path(configured)
        return path if path.is_absolute() else data_root / path
    return data_root / "ip2region.xdb"


class XdbSearcher:
    """只读、线程安全的 ip2region xdb 搜索器。"""

    def __init__(self, path: Path):
        self.path = path
        self._content: Optional[bytes] = None
        self._mtime: Optional[float] = None
        self._lock = threading.Lock()

    def _load(self) -> Optional[bytes]:
        try:
            stat = self.path.stat()
        except OSError:
            self._content = None
            self._mtime = None
            return None
        if self._content is not None and self._mtime == stat.st_mtime:
            return self._content
        with self._lock:
            if self._content is not None and self._mtime == stat.st_mtime:
                return self._content
            try:
                content = self.path.read_bytes()
            except OSError as exc:
                logger.warning("读取 ip2region 数据库失败: %s", exc)
                return None
            if len(content) < MIN_XDB_SIZE:
                logger.warning("ip2region 数据库文件过小，已忽略: %s", self.path)
                return None
            self._content = content
            self._mtime = stat.st_mtime
            return content

    @staticmethod
    def _ip_to_int(ip: str) -> Optional[int]:
        try:
            parsed = ip_address(ip)
        except ValueError:
            return None
        if isinstance(parsed, IPv4Address):
            return int(parsed)
        return None

    def search(self, ip: str) -> str:
        ip_int = self._ip_to_int(ip)
        if ip_int is None:
            return ""
        content = self._load()
        if content is None:
            return ""

        il0 = (ip_int >> 24) & 0xFF
        il1 = (ip_int >> 16) & 0xFF
        vector_offset = (
            HEADER_INFO_LENGTH
            + (il0 * VECTOR_INDEX_COLS + il1) * VECTOR_INDEX_SIZE
        )
        try:
            start_ptr = int.from_bytes(content[vector_offset : vector_offset + 4], "little")
            end_ptr = int.from_bytes(content[vector_offset + 4 : vector_offset + 8], "little")
            if not start_ptr or end_ptr < start_ptr:
                return ""
            low, high = 0, (end_ptr - start_ptr) // SEGMENT_INDEX_SIZE
            while low <= high:
                mid = (low + high) >> 1
                pos = start_ptr + mid * SEGMENT_INDEX_SIZE
                seg_start = int.from_bytes(content[pos : pos + 4], "little")
                seg_end = int.from_bytes(content[pos + 4 : pos + 8], "little")
                if ip_int < seg_start:
                    high = mid - 1
                elif ip_int > seg_end:
                    low = mid + 1
                else:
                    # xdb 3.0 的段索引布局是 startIp(4)+endIp(4)+
                    # dataLen(2)+dataPtr(4)；旧版 2.0 是 dataPtr 在前。
                    # 官方 v4 库当前为 3.0，按新布局解析。
                    data_len = int.from_bytes(content[pos + 8 : pos + 10], "little")
                    data_ptr = int.from_bytes(content[pos + 10 : pos + 14], "little")
                    if data_ptr + data_len > len(content):
                        return ""
                    return content[data_ptr : data_ptr + data_len].decode(
                        "utf-8", errors="replace"
                    )
        except (IndexError, ValueError):
            return ""
        return ""

    def reload(self) -> None:
        with self._lock:
            self._content = None
            self._mtime = None


_searcher = XdbSearcher(xdb_path())
_download_lock = asyncio.Lock()


def normalize_region(raw: str) -> str:
    """把 ``中国|0|广东省|深圳市|电信`` 归一成 ``中国 广东省 深圳市``。"""
    raw = str(raw or "").strip()
    if not raw or raw in {"0", "|||"}:
        return ""
    parts = [part.strip() for part in raw.split("|")]
    cleaned = [part for part in parts if part and part != "0"]
    # 前四段通常是 国家/省/市/区，运营商放最后；展示时保留运营商更有溯源价值。
    return " ".join(cleaned[:5])


def lookup(ip: str) -> str:
    """同步查询（未启用/无库/无结果时返回空字符串）。"""
    global _searcher
    if not int(getattr(settings, "ip2region_enabled", 1) or 0):
        return ""
    # 管理员可能在运行期修改数据库路径；路径变化时切换到新的搜索器。
    expected = xdb_path()
    if _searcher.path != expected:
        _searcher = XdbSearcher(expected)
    return normalize_region(_searcher.search(ip))


async def lookup_async(ip: str) -> str:
    if not ip:
        return ""
    try:
        return await asyncio.to_thread(lookup, ip)
    except Exception:  # noqa: BLE001 - 归属地永远不能影响业务
        return ""


def status() -> dict:
    path = xdb_path()
    try:
        size = path.stat().st_size
        exists = size >= MIN_XDB_SIZE
    except OSError:
        size = 0
        exists = False
    return {
        "enabled": bool(int(getattr(settings, "ip2region_enabled", 1) or 0)),
        "auto_download": bool(int(getattr(settings, "ip2region_auto_download", 1) or 0)),
        "path": str(path),
        "exists": exists,
        "size": size,
        "download_url": getattr(settings, "ip2region_download_url", ""),
    }


async def download_xdb(url: str | None = None, timeout: int = 60) -> dict:
    """下载/更新 xdb。成功后自动重新加载。"""
    import aiohttp  # 运行期导入，避免模块加载即引入 aiohttp

    configured = str(getattr(settings, "ip2region_download_url", "") or "").strip()
    candidates = [url or configured]
    if not url:
        candidates.extend(DEFAULT_XDB_MIRRORS)
    candidates = list(dict.fromkeys(item for item in candidates if item))

    path = xdb_path()
    path.parent.mkdir(parents=True, exist_ok=True)
    errors: list[str] = []
    async with _download_lock:
        async with aiohttp.ClientSession(
            timeout=aiohttp.ClientTimeout(total=timeout),
            headers={"User-Agent": "FileCodeBox/ip2region"},
        ) as session:
            for candidate in candidates:
                try:
                    async with session.get(candidate, allow_redirects=True) as response:
                        if response.status != 200:
                            errors.append(f"{candidate} -> HTTP {response.status}")
                            continue
                        # 边下边写临时文件，避免中断留下半个库。
                        fd, tmp_name = tempfile.mkstemp(
                            prefix="ip2region-", suffix=".xdb.tmp", dir=str(path.parent)
                        )
                        try:
                            total = 0
                            with os.fdopen(fd, "wb") as handle:
                                async for chunk in response.content.iter_chunked(256 * 1024):
                                    total += len(chunk)
                                    handle.write(chunk)
                            if total < MIN_XDB_SIZE:
                                errors.append(f"{candidate} -> 文件过小 ({total} 字节)")
                                os.unlink(tmp_name)
                                continue
                            os.replace(tmp_name, path)
                        except Exception:
                            try:
                                os.unlink(tmp_name)
                            except OSError:
                                pass
                            raise
                    global _searcher
                    _searcher = XdbSearcher(path)
                    logger.info("ip2region 数据库已更新: %s (%s 字节)", path, total)
                    return {"ok": True, "path": str(path), "size": total}
                except Exception as exc:  # noqa: BLE001 - 逐个镜像降级
                    errors.append(f"{candidate} -> {exc}")
        return {"ok": False, "path": str(path), "errors": errors}


async def ensure_xdb() -> None:
    """启动后台任务调用：缺库且允许自动下载时补一次。"""
    if not int(getattr(settings, "ip2region_enabled", 1) or 0):
        return
    path = xdb_path()
    try:
        if path.stat().st_size >= MIN_XDB_SIZE:
            return
    except OSError:
        pass
    if not int(getattr(settings, "ip2region_auto_download", 1) or 0):
        logger.info("ip2region 数据库不存在，且未开启自动下载，IP 归属地将显示为空")
        return
    logger.info("ip2region 数据库不存在，开始自动下载...")
    result = await download_xdb()
    if not result.get("ok"):
        logger.warning("ip2region 数据库自动下载失败: %s", result.get("errors"))
