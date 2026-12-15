
import pytest

from apps.base.models import KeyValue


@pytest.mark.asyncio
async def test_mcp_initialize_and_list_tools(initialized_client):
    init_response = await initialized_client.post(
        "/mcp",
        json={"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {}},
    )
    assert init_response.status_code == 200
    assert init_response.json()["result"]["capabilities"]["tools"]

    tools_response = await initialized_client.post(
        "/mcp", json={"jsonrpc": "2.0", "id": 2, "method": "tools/list"}
    )
    assert tools_response.status_code == 200
    assert {tool["name"] for tool in tools_response.json()["result"]["tools"]} == {
        "share_text",
        "share_file",
    }


@pytest.mark.asyncio
async def test_mcp_rejects_cross_origin_requests(initialized_client):
    response = await initialized_client.post(
        "/mcp",
        json={"jsonrpc": "2.0", "id": 3, "method": "tools/list"},
        headers={"origin": "https://attacker.invalid"},
    )
    assert response.status_code == 403


@pytest.mark.asyncio
async def test_mcp_token_can_be_required(initialized_client):
    from core.settings import settings

    record = await KeyValue.filter(key="settings").first()
    config = dict(record.value)
    config["mcp_require_token"] = 1
    record.value = config
    await record.save()
    settings.user_config = config

    response = await initialized_client.post(
        "/mcp",
        json={
            "jsonrpc": "2.0",
            "id": 4,
            "method": "tools/call",
            "params": {"name": "share_text", "arguments": {"text": "private"}},
        },
    )
    assert response.status_code == 401
    from apps.admin.dependencies import create_token

    token = create_token({"is_admin": True})
    authorized = await initialized_client.post(
        "/mcp",
        headers={"authorization": f"Bearer {token}"},
        json={
            "jsonrpc": "2.0",
            "id": 6,
            "method": "tools/call",
            "params": {"name": "share_text", "arguments": {"text": "private"}},
        },
    )
    assert authorized.status_code == 200
    assert "/#/?code=" in authorized.json()["result"]["structuredContent"]["url"]


@pytest.mark.asyncio
async def test_mcp_request_body_limit_is_configurable(initialized_client):
    from core.settings import settings

    record = await KeyValue.filter(key="settings").first()
    config = dict(record.value)
    config["mcp_max_body_size"] = 64
    record.value = config
    await record.save()
    settings.user_config = config

    response = await initialized_client.post(
        "/mcp",
        content=b'{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"pad":"' + b"x" * 200 + b'"}}',
        headers={"content-type": "application/json"},
    )
    assert response.status_code == 413, response.text


@pytest.mark.asyncio
async def test_disabled_admin_token_cannot_use_mcp(initialized_client):
    """被禁用的管理员，旧 JWT 不能继续通过 MCP 上传。"""
    from core.settings import settings
    from tests.conftest import TEST_ADMIN_PASSWORD

    record = await KeyValue.filter(key="settings").first()
    config = dict(record.value)
    config["mcp_require_token"] = 1
    record.value = config
    await record.save()
    settings.user_config = config

    root_login = await initialized_client.post(
        "/auth/login",
        json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
    )
    root_token = root_login.json()["detail"]["token"]

    created = await initialized_client.post(
        "/admin/users",
        json={
            "username": "admin2",
            "email": "admin2@example.com",
            "password": "{{SECRET_gx4m2pqa}}",
            "role": "admin",
            "expire_days": 30,
        },
        headers={"Authorization": f"Bearer {root_token}"},
    )
    assert created.status_code == 200, created.text
    user_id = created.json()["detail"]["user"]["id"]

    login = await initialized_client.post(
        "/auth/login",
        json={"account": "admin2", "password": "{{SECRET_gx4m2pqa}}"},
    )
    admin2_token = login.json()["detail"]["token"]

    disabled = await initialized_client.patch(
        f"/admin/users/{user_id}",
        json={"status": "disabled"},
        headers={"Authorization": f"Bearer {root_token}"},
    )
    assert disabled.status_code == 200, disabled.text

    response = await initialized_client.post(
        "/mcp",
        headers={"authorization": f"Bearer {admin2_token}"},
        json={
            "jsonrpc": "2.0",
            "id": 7,
            "method": "tools/call",
            "params": {"name": "share_text", "arguments": {"text": "nope"}},
        },
    )
    assert response.status_code == 401, response.text
