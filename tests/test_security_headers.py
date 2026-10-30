"""响应安全头：控制台使用严格 CSP，其余页面也带基础防护头。"""

import pytest

from main import CONSOLE_CSP


async def test_health_is_reachable_before_setup(client):
    """存活探针不能依赖初始化状态，否则容器首次启动会被标成 unhealthy。"""
    response = await client.get("/health", headers={"Accept": "application/json"})
    assert response.status_code == 200, response.text
    detail = response.json()["detail"]
    assert detail["status"] == "ok"
    assert detail["initialized"] is False


@pytest.mark.usefixtures("initialized_client")
class TestSecurityHeaders:
    async def test_console_sets_strict_csp_and_denies_framing(
        self, initialized_client
    ):
        response = await initialized_client.get("/console/")
        assert response.status_code == 200, response.text
        assert response.headers["content-security-policy"] == CONSOLE_CSP
        assert response.headers["x-frame-options"] == "DENY"
        assert response.headers["x-content-type-options"] == "nosniff"

    async def test_console_assets_carry_the_same_headers(self, initialized_client):
        response = await initialized_client.get("/console/app.js")
        assert response.status_code == 200, response.text
        assert response.headers["content-security-policy"] == CONSOLE_CSP

    async def test_api_responses_get_baseline_headers(self, initialized_client):
        response = await initialized_client.get("/auth/config")
        assert response.status_code == 200, response.text
        assert response.headers["x-content-type-options"] == "nosniff"
        assert response.headers["referrer-policy"] == "strict-origin-when-cross-origin"
        assert "content-security-policy" not in response.headers

    async def test_csp_does_not_allow_inline_scripts(self):
        # style 需要允许内联（进度条），script 不允许——这是防 XSS 的关键。
        assert "script-src 'self'" in CONSOLE_CSP
        assert "script-src 'self' 'unsafe-inline'" not in CONSOLE_CSP
        assert "object-src 'none'" in CONSOLE_CSP
        assert "frame-ancestors 'none'" in CONSOLE_CSP
