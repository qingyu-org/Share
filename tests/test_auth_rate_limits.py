"""认证类端点必须按 IP 限流，避免注册滥用、验证码轰炸和暴力重置。

限制值与 upload/login 一样是进程内状态，`client` fixture 会在每个测试前清空，
所以这里直接打满阈值即可（不依赖其它测试的调用次数）。
"""
import pytest

from apps.base.utils import ip_limit


@pytest.mark.usefixtures("initialized_client")
class TestAuthEndpointRateLimits:
    async def test_register_is_rate_limited_per_ip(self, initialized_client):
        # 注册默认关闭：前 5 次是 403（业务拒绝），第 6 次才应该被限流拦住。
        for _ in range(5):
            response = await initialized_client.post(
                "/auth/register",
                json={
                    "username": "spam",
                    "email": "spam@example.com",
                    "password": "spam-password",
                    "code": "000000",
                },
            )
            assert response.status_code == 403, response.text

        blocked = await initialized_client.post(
            "/auth/register",
            json={
                "username": "spam",
                "email": "spam@example.com",
                "password": "spam-password",
                "code": "000000",
            },
        )
        assert blocked.status_code == 423, blocked.text

    async def test_email_code_is_rate_limited_per_ip(self, initialized_client):
        # 未注册邮箱在 reset 场景下直接返回成功（防枚举），不会走到 SMTP。
        for index in range(10):
            response = await initialized_client.post(
                "/auth/email-code",
                json={"email": f"victim{index}@example.com", "purpose": "reset"},
            )
            # 未注册邮箱在 reset 场景下直接返回成功（防枚举），不会真发信。
            assert response.status_code == 200, response.text

        blocked = await initialized_client.post(
            "/auth/email-code",
            json={"email": "victim10@example.com", "purpose": "reset"},
        )
        assert blocked.status_code == 423, blocked.text

    async def test_password_reset_is_rate_limited_per_ip(self, initialized_client):
        for _ in range(5):
            response = await initialized_client.post(
                "/auth/reset-password",
                json={
                    "email": "nobody@example.com",
                    "code": "000000",
                    "new_password": "new-password-1",
                },
            )
            assert response.status_code == 400, response.text

        blocked = await initialized_client.post(
            "/auth/reset-password",
            json={
                "email": "nobody@example.com",
                "code": "000000",
                "new_password": "new-password-1",
            },
        )
        assert blocked.status_code == 423, blocked.text

    async def test_oauth_start_is_rate_limited(self, initialized_client):
        for _ in range(20):
            response = await initialized_client.get(
                "/auth/oauth/missing/start", follow_redirects=False
            )
            assert response.status_code == 403, response.text

        blocked = await initialized_client.get(
            "/auth/oauth/missing/start", follow_redirects=False
        )
        assert blocked.status_code == 423, blocked.text

    async def test_password_change_attempts_share_the_login_budget(
        self, initialized_client
    ):
        from tests.conftest import TEST_ADMIN_PASSWORD

        login = await initialized_client.post(
            "/auth/login",
            json={"account": "admin", "password": TEST_ADMIN_PASSWORD},
        )
        assert login.status_code == 200, login.text
        token = login.json()["detail"]["token"]
        headers = {"Authorization": f"Bearer {token}"}

        for _ in range(5):
            response = await initialized_client.post(
                "/auth/password",
                json={
                    "current_password": "{{SECRET_wrongpass}}",
                    "new_password": "{{SECRET_newpass99}}",
                },
                headers=headers,
            )
            assert response.status_code == 400, response.text

        blocked = await initialized_client.post(
            "/auth/password",
            json={
                "current_password": "{{SECRET_wrongpass}}",
                "new_password": "{{SECRET_newpass99}}",
            },
            headers=headers,
        )
        assert blocked.status_code == 423, blocked.text

    async def test_limits_do_not_leak_between_endpoints(self, initialized_client):
        for _ in range(5):
            await initialized_client.post(
                "/auth/register",
                json={
                    "username": "spam",
                    "email": "spam@example.com",
                    "password": "spam-password",
                    "code": "000000",
                },
            )
        assert ip_limit["register"].ips
        # 注册被限流不应影响登录（登录有独立的计数器）。
        assert "login" not in {
            key for key, limiter in ip_limit.items() if limiter.ips
        }
