"""SMTP 邮件发送（仅标准库，线程池执行，避免阻塞事件循环）。"""
from __future__ import annotations

import asyncio
import html as html_lib
import re
import smtplib
import ssl
from email.header import Header
from email.mime.text import MIMEText
from email.utils import formataddr

from core.settings import settings

EMAIL_RE = re.compile(r"^[A-Za-z0-9.!#$%&'*+/=?^_`{|}~-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+$")


def normalize_email(email: str) -> str:
    return str(email or "").strip().lower()


def is_valid_email(email: str) -> bool:
    return bool(EMAIL_RE.match(email)) and len(email) <= 254


def smtp_configured() -> bool:
    host = str(getattr(settings, "smtp_host", "") or "").strip()
    sender = str(getattr(settings, "smtp_from", "") or "").strip()
    return bool(int(getattr(settings, "smtp_enabled", 0) or 0) and host and sender)


def _send_sync(to_email: str, subject: str, text_body: str, html_body: str = "") -> None:
    host = str(getattr(settings, "smtp_host", "") or "").strip()
    port = int(getattr(settings, "smtp_port", 587) or 587)
    username = str(getattr(settings, "smtp_username", "") or "")
    password = str(getattr(settings, "smtp_password", "") or "")
    from_addr = str(getattr(settings, "smtp_from", "") or "").strip() or username
    from_name = str(getattr(settings, "smtp_from_name", "") or "FileCodeBox")
    use_tls = bool(int(getattr(settings, "smtp_use_tls", 1) or 0))
    use_ssl = bool(int(getattr(settings, "smtp_use_ssl", 0) or 0))

    if html_body:
        message = MIMEText(html_body, "html", "utf-8")
    else:
        message = MIMEText(text_body, "plain", "utf-8")
    message["Subject"] = subject
    message["From"] = formataddr((str(Header(from_name, "utf-8")), from_addr))
    message["To"] = to_email

    if use_ssl:
        context = ssl.create_default_context()
        with smtplib.SMTP_SSL(host, port, timeout=20, context=context) as server:
            if username:
                server.login(username, password)
            server.send_message(message)
        return

    with smtplib.SMTP(host, port, timeout=20) as server:
        server.ehlo()
        if use_tls:
            context = ssl.create_default_context()
            server.starttls(context=context)
            server.ehlo()
        if username:
            server.login(username, password)
        server.send_message(message)


async def send_email(to_email: str, subject: str, text_body: str, html_body: str = "") -> None:
    if not smtp_configured():
        raise RuntimeError("SMTP 尚未配置")
    await asyncio.to_thread(_send_sync, to_email, subject, text_body, html_body)


def build_code_mail(site_name: str, code: str, purpose: str) -> tuple[str, str, str]:
    action = {
        "register": "注册账号",
        "login": "登录账号",
        "reset": "重置密码",
    }.get(purpose, "验证身份")
    minutes = max(1, int(getattr(settings, "email_code_ttl_seconds", 600) or 600) // 60)
    subject = f"【{site_name}】{action}验证码"
    safe_site_name = html_lib.escape(site_name)
    text = (
        f"您正在{action}，验证码为：{code}\n\n"
        f"验证码 {minutes} 分钟内有效，请勿泄露给他人。\n"
        f"如果这不是您本人的操作，请忽略本邮件。"
    )
    html = (
        f"<div style=\"font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',sans-serif;"
        f"max-width:480px;margin:0 auto;padding:24px;color:#18181b\">"
        f"<h2 style=\"font-size:18px;margin:0 0 12px\">{safe_site_name}</h2>"
        f"<p style=\"color:#52525b;margin:0 0 18px\">您正在{action}，请输入以下验证码：</p>"
        f"<div style=\"font-size:30px;font-weight:700;letter-spacing:8px;"
        f"padding:14px 18px;border-radius:12px;background:#f4f4f5;text-align:center\">{code}</div>"
        f"<p style=\"color:#71717a;font-size:13px;margin:18px 0 0\">"
        f"验证码 {minutes} 分钟内有效，请勿泄露给他人。若非本人操作请忽略本邮件。</p>"
        f"</div>"
    )
    return subject, text, html
