"""One global upload_size for text, MCP and presigned confirmation."""

import datetime

import pytest
from fastapi import HTTPException
from starlette.requests import Request

from apps.base import mcp
from apps.base.models import FileCodes, KeyValue, PresignUploadSession
from apps.base.services import FileUploadService
from core.settings import settings
from core.storage import storages
from core.utils import get_now
from tests.conftest import TEST_ADMIN_PASSWORD

USER_PASSWORD = "alice-test-password"


@pytest.fixture(autouse=True)
def _reset_runtime_settings():
    """Older suites may leave the process-global snapshot initialized."""
    import apps.base.config as config_module

    original = dict(settings.user_config)
    settings.user_config = {}
    config_module._config_cached_until = 0.0
    try:
        yield
    finally:
        settings.user_config = original


async def _set_db_config(key: str, value):
    record = await KeyValue.filter(key="settings").first()
    config = dict(record.value or {})
    config[key] = value
    record.value = config
    await record.save()
    settings.user_config = config


def _auth(token: str) -> dict:
    return {"Authorization": f"Bearer {token}"}


async def _admin_token(client) -> str:
    response = await client.post(
        "/auth/login",
        json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
    )
    assert response.status_code == 200, response.text
    return response.json()["detail"]["token"]


async def _user_token(client, admin: str) -> str:
    created = await client.post(
        "/admin/users",
        json={
            "username": "alice",
            "email": "alice@example.com",
            "password": USER_PASSWORD,
            "expire_days": 30,
        },
        headers=_auth(admin),
    )
    assert created.status_code == 200, created.text
    login = await client.post(
        "/auth/login", json={"account": "alice", "password": USER_PASSWORD}
    )
    assert login.status_code == 200, login.text
    return login.json()["detail"]["token"]


@pytest.mark.usefixtures("initialized_client")
class TestTextSize:
    async def test_text_uses_global_upload_size(self, initialized_client):
        admin = await _admin_token(initialized_client)
        token = await _user_token(initialized_client, admin)
        await _set_db_config("upload_size", 5)

        blocked = await initialized_client.post(
            "/share/text/",
            data={"text": "123456", "expire_value": "1", "expire_style": "day"},
            headers=_auth(token),
        )
        assert blocked.status_code == 403, blocked.text
        assert "超过限制" in blocked.json()["detail"]

        allowed = await initialized_client.post(
            "/share/text/",
            data={"text": "12345", "expire_value": "1", "expire_style": "day"},
            headers=_auth(token),
        )
        assert allowed.status_code == 200, allowed.text


@pytest.mark.usefixtures("db")
class TestMcpTextSize:
    async def test_mcp_text_uses_global_upload_size(self):
        original = dict(settings.user_config)
        settings.user_config = {
            **original,
            "upload_size": 5,
            "open_upload": 1,
            "mcp_require_token": 0,
        }
        request = Request(
            {
                "type": "http",
                "method": "POST",
                "path": "/mcp",
                "headers": [],
                "query_string": b"",
                "client": ("127.0.0.1", 12345),
                "server": ("test", 80),
                "scheme": "http",
            }
        )
        try:
            with pytest.raises(ValueError) as excinfo:
                await mcp._call_tool(request, "share_text", {"text": "123456"})
        finally:
            settings.user_config = original
        assert "超过限制" in str(excinfo.value)
        assert await FileCodes.filter(text="123456").count() == 0


class _FakeDirectStorage:
    def __init__(self, size):
        self.size = size
        self.deleted = False

    async def file_exists(self, save_path: str) -> bool:
        return True

    async def get_file_size(self, save_path: str):
        return self.size

    async def delete_file(self, file_code) -> None:
        self.deleted = True


async def _direct_session(declared_size: int) -> PresignUploadSession:
    return await PresignUploadSession.create(
        upload_id=f"direct-{declared_size}-{id(object())}",
        file_name="a.bin",
        file_size=declared_size,
        save_path="share/direct/a.bin",
        mode="direct",
        owner_id=None,
        expire_value=1,
        expire_style="day",
        expires_at=(await get_now()) + datetime.timedelta(minutes=15),
    )


@pytest.fixture
def fake_direct_storage(monkeypatch):
    original = dict(storages)
    holder = {}

    def install(size: int) -> _FakeDirectStorage:
        storage = _FakeDirectStorage(size)
        storages["local"] = lambda: storage
        holder["storage"] = storage
        return storage

    try:
        yield install
    finally:
        storages.clear()
        storages.update(original)


@pytest.mark.usefixtures("db")
class TestPresignedDirectSize:
    async def test_oversized_object_is_rejected_and_removed(
        self, fake_direct_storage
    ):
        storage = fake_direct_storage(50)
        session = await _direct_session(declared_size=5)
        original = dict(settings.user_config)
        settings.user_config = {**original, "upload_size": 10}
        try:
            with pytest.raises(HTTPException) as excinfo:
                await FileUploadService.confirm_direct_upload(session)
        finally:
            settings.user_config = original
        assert excinfo.value.status_code == 403
        assert "超过限制" in str(excinfo.value.detail)
        assert storage.deleted is True
        assert await PresignUploadSession.filter(upload_id=session.upload_id).exists() is False
        assert await FileCodes.filter(uuid_file_name="a.bin").count() == 0

    async def test_declared_size_must_match_the_real_object(
        self, fake_direct_storage
    ):
        storage = fake_direct_storage(2000)
        session = await _direct_session(declared_size=5)
        original = dict(settings.user_config)
        settings.user_config = {**original, "upload_size": 100000}
        try:
            with pytest.raises(HTTPException) as excinfo:
                await FileUploadService.confirm_direct_upload(session)
        finally:
            settings.user_config = original
        assert excinfo.value.status_code == 400
        assert "不符" in str(excinfo.value.detail)
        assert storage.deleted is True
        assert await FileCodes.filter(uuid_file_name="a.bin").count() == 0

    async def test_matching_object_records_its_real_size(
        self, fake_direct_storage
    ):
        fake_direct_storage(8)
        session = await _direct_session(declared_size=8)
        original = dict(settings.user_config)
        settings.user_config = {**original, "upload_size": 100}
        try:
            code = await FileUploadService.confirm_direct_upload(session)
        finally:
            settings.user_config = original
        assert code
        record = await FileCodes.filter(code=code).first()
        assert record is not None
        assert record.size == 8
        assert await PresignUploadSession.filter(upload_id=session.upload_id).exists() is False
