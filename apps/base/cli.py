"""离线维护命令。

用法（需先停止服务，且操作者拥有本地数据卷访问权限）：

    python -m apps.base.cli reset-admin-password

命令通过交互式输入读取新密码，不接受命令行参数传入明文密码，也不在日志中
输出密码。重置成功后旧的管理端会话因 JWT 密钥轮换而全部失效，其他配置、
普通用户与分享记录保持不变。
"""
from __future__ import annotations

import argparse
import asyncio
import getpass
import os
import sys
from typing import Any, Callable, Sequence

from tortoise import Tortoise

from apps.base.models import KeyValue
from core.database import get_db_config
from core.security import generate_jwt_secret
from core.utils import hash_password


class RecoveryError(RuntimeError):
    """可预期的恢复失败（不改动数据库）。"""


def _min_length(stored: dict[str, Any]) -> int:
    try:
        return max(6, int(stored.get("password_min_length", 8) or 8))
    except (TypeError, ValueError):
        return 8


def validate_recovery_password(new_password: str, stored: dict[str, Any]) -> str:
    value = str(new_password or "")
    min_length = _min_length(stored)
    if len(value) < min_length:
        raise RecoveryError(f"密码至少需要 {min_length} 位")
    if len(value) > 128:
        raise RecoveryError("密码不能超过 128 位")
    return value


async def reset_admin_password_record(new_password: str) -> dict[str, str]:
    """在已初始化的数据库连接上更新管理员密码与 jwt_secret。"""
    record = await KeyValue.filter(key="settings").first()
    if not record or not isinstance(record.value, dict):
        raise RecoveryError("系统尚未初始化或配置不存在，请先完成初始化")
    stored = dict(record.value)
    # 所有校验与哈希都发生在写入之前；写入使用单行保存，失败不会半更新。
    value = validate_recovery_password(new_password, stored)
    hashed = hash_password(value)
    new_secret = generate_jwt_secret()
    stored["admin_token"] = hashed
    stored["jwt_secret"] = new_secret
    record.value = stored
    await record.save(update_fields=["value"])
    return {"admin_username": str(stored.get("admin_username") or "admin")}


async def reset_admin_password_offline(
    new_password: str, *, db_config: dict[str, Any] | None = None
) -> dict[str, str]:
    """连接本地 SQLite 数据库并执行重置；只读校验失败时不会写入。"""
    config = db_config or get_db_config()
    if db_config is None:
        file_path = (
            config.get("connections", {})
            .get("default", {})
            .get("credentials", {})
            .get("file_path")
        )
        if not file_path or not os.path.isfile(file_path):
            raise RecoveryError("数据库文件不存在，请先启动服务完成初始化")
    await Tortoise.init(config=config)
    try:
        return await reset_admin_password_record(new_password)
    finally:
        await Tortoise.close_connections()


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="python -m apps.base.cli",
        description="FileCodeBox 离线维护命令（请先停止服务再运行）",
    )
    subparsers = parser.add_subparsers(dest="command", required=True)
    subparsers.add_parser(
        "reset-admin-password",
        help="离线重置管理员密码并轮换 JWT 密钥（交互式输入新密码）",
    )
    return parser


def _prompt_password(prompt: Callable[[str], str]) -> str:
    first = prompt("新管理员密码（输入不回显）: ")
    second = prompt("再次输入新管理员密码: ")
    if first != second:
        raise RecoveryError("两次输入的密码不一致")
    if len(first) < 6:
        raise RecoveryError("密码至少需要 6 位")
    if len(first) > 128:
        raise RecoveryError("密码不能超过 128 位")
    return first


def main(
    argv: Sequence[str] | None = None,
    *,
    prompt: Callable[[str], str] = getpass.getpass,
) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    if args.command != "reset-admin-password":
        parser.error("未知命令")
    try:
        new_password = _prompt_password(prompt)
        result = asyncio.run(reset_admin_password_offline(new_password))
    except RecoveryError as exc:
        print(f"重置失败: {exc}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("已取消", file=sys.stderr)
        return 130
    except Exception as exc:  # noqa: BLE001 - CLI 需要给出可读错误且不泄露密码
        print(f"重置失败: {exc}", file=sys.stderr)
        return 1
    print(
        f"管理员账号 {result['admin_username']} 的密码已重置，"
        "现有登录会话已全部失效。"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
