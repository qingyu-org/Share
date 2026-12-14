"""离线重置管理员密码：校验失败不改库、保留其他数据、不回显明文。"""

import copy

import pytest

from apps.base import cli
from apps.base.models import FileCodes, KeyValue, User
from core.utils import hash_password, verify_password


def _stored(**overrides):
    value = {
        "admin_token": hash_password("{{SECRET_oldpass1}}"),
        "jwt_secret": "s" * 48,
        "admin_username": "rootadmin",
        "name": "recovery-site",
        "upload_size": 1024,
    }
    value.update(overrides)
    return value


@pytest.mark.usefixtures("db")
class TestAdminRecoveryRecord:
    async def test_reset_updates_only_admin_token_and_jwt_secret(self):
        await KeyValue.create(key="settings", value=_stored())
        user = await User.create(
            username="keep-user",
            email="keep@example.com",
            password_hash=hash_password("{{SECRET_keep1234}}"),
        )
        await FileCodes.create(
            code="keep-share", owner_id=user.id, size=1, text="hello"
        )

        result = await cli.reset_admin_password_record("{{SECRET_newpass9}}")
        assert result == {"admin_username": "rootadmin"}
        record = await KeyValue.get(key="settings")
        stored = record.value
        assert verify_password("{{SECRET_newpass9}}", stored["admin_token"])
        assert not verify_password(
            "{{SECRET_oldpass1}}", stored["admin_token"]
        )
        assert stored["jwt_secret"] != "s" * 48
        assert len(stored["jwt_secret"]) >= 32
        assert stored["admin_username"] == "rootadmin"
        assert stored["name"] == "recovery-site"
        assert stored["upload_size"] == 1024
        assert await User.filter(id=user.id).exists()
        assert await FileCodes.filter(code="keep-share").exists()

    async def test_invalid_new_password_leaves_database_unchanged(self):
        original = _stored(**{"password_min_length": 12})
        await KeyValue.create(key="settings", value=original)
        before = copy.deepcopy(original)
        with pytest.raises(cli.RecoveryError):
            await cli.reset_admin_password_record("short-pw")
        record = await KeyValue.get(key="settings")
        assert record.value == before

    async def test_missing_settings_row_is_rejected_without_creating_one(self):
        with pytest.raises(cli.RecoveryError):
            await cli.reset_admin_password_record("{{SECRET_newpass9}}")
        assert not await KeyValue.filter(key="settings").exists()


def test_cli_prompt_success_does_not_echo_password(monkeypatch, capsys):
    seen = {}

    async def fake_offline(new_password: str):
        seen["value"] = new_password
        return {"admin_username": "admin"}

    monkeypatch.setattr(cli, "reset_admin_password_offline", fake_offline)
    answers = iter(["{{SECRET_cli_new1}}", "{{SECRET_cli_new1}}"])
    exit_code = cli.main(
        ["reset-admin-password"], prompt=lambda _prompt: next(answers)
    )
    captured = capsys.readouterr()
    assert exit_code == 0
    assert seen["value"] == "{{SECRET_cli_new1}}"
    assert "{{SECRET_cli_new1}}" not in captured.out
    assert "{{SECRET_cli_new1}}" not in captured.err
    assert "现有登录会话已全部失效" in captured.out


def test_cli_prompt_mismatch_aborts_before_touching_database(monkeypatch, capsys):
    async def should_not_run(_new_password):
        raise AssertionError("密码两次输入不一致时不得执行重置")

    monkeypatch.setattr(cli, "reset_admin_password_offline", should_not_run)
    answers = iter(["{{SECRET_cli_new1}}", "{{SECRET_cli_new2}}"])
    exit_code = cli.main(
        ["reset-admin-password"], prompt=lambda _prompt: next(answers)
    )
    captured = capsys.readouterr()
    assert exit_code == 1
    assert "不一致" in captured.err
    assert "{{SECRET_cli_new1}}" not in captured.out + captured.err
    assert "{{SECRET_cli_new2}}" not in captured.out + captured.err
