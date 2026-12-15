from typing import Any
# @Time    : 2023/8/15 09:51
# @Author  : Lan
# @File    : settings.py
# @Software: PyCharm
from pathlib import Path

ADMIN_SESSION_EXPIRE_DEFAULT = 30 * 24 * 60 * 60
ADMIN_SESSION_EXPIRE_MIN = 24 * 60 * 60
ADMIN_SESSION_EXPIRE_MAX = 365 * 24 * 60 * 60

# 管理端是否保存过认证设置（内部键，不对外暴露）。用于区分“部署者已在控制台
# 明确配置注册/登录策略”的站点与升级前或直接写入配置的旧站点：前者总注册
# 开关对所有 OAuth 新建账号入口生效，后者沿用旧行为，避免升级后既有部署
# 突然无法用 OAuth 登录创建账号。启用 OAuth 登录/注册只能通过管理端保存认证
# 设置完成，因此真实站点一旦可用 OAuth，本标记必然已置位。
AUTH_POLICY_SAVED_KEY = "auth_policy_saved"

BASE_DIR = Path(__file__).resolve().parent.parent
data_root = BASE_DIR / "data"

if not data_root.exists():
    data_root.mkdir(parents=True, exist_ok=True)

DEFAULT_CONFIG: dict[str, Any] = {
    "file_storage": "local",
    "storage_path": "",
    "storage_limit": 0,
    "name": "清羽中转",
    "description": "qingyu share · 轻量、安全的文件与文本中转站",
    # 站点图标：支持 http(s) 地址、站内路径或 data:image/*；留空使用默认字母图标。
    "site_icon": "",
    # 站点对外根地址（如 https://files.example.com）。配置后用于生成 OAuth
    # 回调地址，不信任请求 Host 头；留空则按请求推断（兼容旧部署）。
    "public_url": "",
    "notify_title": "系统通知",
    "notify_content": '欢迎使用 FileCodeBox，本程序开源于 <a href="https://github.com/vastsa/FileCodeBox" target="_blank">Github</a> ，欢迎Star和Fork。',
    "page_explain": "请勿上传或分享违法内容。根据《中华人民共和国网络安全法》、《中华人民共和国刑法》、《中华人民共和国治安管理处罚法》等相关规定。 传播或存储违法、违规内容，会受到相关处罚，严重者将承担刑事责任。本站坚决配合相关部门，确保网络内容的安全，和谐，打造绿色网络环境。",
    "keywords": "清羽中转站, 文件中转, 口令分享, 文件中转站, FileCodeBox",
    "s3_access_key_id": "",
    "s3_secret_access_key": "",
    "s3_bucket_name": "",
    "s3_endpoint_url": "",
    "s3_region_name": "auto",
    "s3_signature_version": "s3v2",
    "s3_hostname": "",
    "s3_addressing_style": "auto",
    "s3_proxy": 0,
    "max_save_seconds": 0,
    "aws_session_token": "",
    "onedrive_domain": "",
    "onedrive_client_id": "",
    "onedrive_username": "",
    "onedrive_password": "",
    "onedrive_root_path": "filebox_storage",
    "onedrive_proxy": 0,
    "webdav_root_path": "filebox_storage",
    "webdav_proxy": 0,
    "admin_token": "",
    # 初始化时设置的管理员账号名；管理员不在 app_users 表中。
    "admin_username": "admin",
    "jwt_secret": "",
    "admin_session_expire": ADMIN_SESSION_EXPIRE_DEFAULT,
    "open_upload": 1,
    # 下载默认免认证；开启后取件也需要登录（与 open_upload 组合成
    # “登录后上传 / 游客可下载”的常用策略）。
    "download_require_login": 0,
    "mcp_require_token": 0,
    # MCP 请求体（Base64 JSON）上限；0 表示不额外限制，仍受 upload_size
    # 换算出的上限与 64MB 硬上限约束。默认 16MB 防止单次请求占用过多内存。
    "mcp_max_body_size": 16 * 1024 * 1024,
    "upload_size": 1024 * 1024 * 10,
    # 分片上传上限：单次会话最多分片数 + 单片字节上限 + 全局并发请求数。
    # 前两者防止客户端用极小分片刷出海量分片文件/记录或提交超大分片，
    # 并发数限制同一时刻驻留内存的分片数量（本地/WebDAV 流式写入时为缓冲，
    # 其他后端为单分片临时数据）。0 表示不限制。
    "max_chunk_count": 1000,
    "max_chunk_size": 16 * 1024 * 1024,
    "max_concurrent_chunk_uploads": 4,
    "allowed_file_types": ["*"],
    "expire_style": ["day", "hour", "minute", "forever", "count"],
    "code_generate_type": "secret",
    "upload_minute": 1,
    "enable_chunk": 0,
    "webdav_url": "",
    "webdav_password": "",
    "webdav_username": "",
    "opacity": 0.9,
    "background": "",
    "upload_count": 10,
    "themes_choices": [
        {
            "name": "2023",
            "key": "themes/2023",
            "author": "Lan",
            "version": "1.0",
        },
        {
            "name": "2024",
            "key": "themes/2024",
            "author": "Lan",
            "version": "1.0",
        },
    ],
    "themes_select": "themes/2024",
    "error_minute": 1,
    "error_count": 10,
    "login_count": 5,
    "login_minute": 15,
    "server_workers": 1,
    "server_host": "0.0.0.0",
    "server_port": 12345,
    "show_admin_addr": 0,
    "robots_text": "User-agent: *\nDisallow: /",
    "trusted_proxies": [],
    "chunk_expire_hours": 24,
    "opendal_scheme": "s3",

    # ---------------- 账户 / 认证 ----------------
    "register_enabled": 0,
    # 管理端保存认证设置后置 1，见文件顶部 AUTH_POLICY_SAVED_KEY 说明。
    AUTH_POLICY_SAVED_KEY: 0,
    "password_login_enabled": 1,
    "email_login_enabled": 1,
    # 邮箱验证码直接登录（无密码），默认关闭。
    "email_code_login_enabled": 0,
    # 注册时是否必须通过邮箱验证码；开启注册时至少要配置 SMTP 或 OAuth。
    "email_register_verify": 1,
    "oauth_login_enabled": 0,
    "oauth_register_enabled": 0,
    # 第三方账号邮箱与本地账号一致时自动绑定，避免重复注册。
    "oauth_auto_link_email": 1,
    "user_session_expire_days": 7,
    "password_min_length": 8,
    # 新用户默认有效期（天），0 表示永不过期。
    "default_user_valid_days": 30,
    "self_renew_enabled": 1,
    "renew_days": 30,
    # 用户有效期上限（天），0 表示不限制。续期不能突破该上限。
    "max_user_valid_days": 365,
    # 每日配额默认值：0 表示不限制。
    "default_daily_upload_bytes": 0,
    "default_daily_download_bytes": 0,
    "default_daily_upload_count": 0,
    "default_daily_download_count": 0,
    # 单用户累计（非每日）限制：0 表示不限制。
    # download_bytes_limit 限制该用户一生能下载的总流量；
    # storage_bytes_limit 限制该用户当前持有文件的总大小。
    "default_download_bytes_limit": 0,
    "default_storage_bytes_limit": 0,
    # 次数式过期单次允许的最大取件次数，防止填超大值变相永久保存。
    "max_expire_count": 1000,
    # 审计/访问日志保留天数（游客与登录用户共用）。
    "log_retention_days": 30,

    # ---------------- SMTP ----------------
    "smtp_enabled": 0,
    "smtp_host": "",
    "smtp_port": 587,
    "smtp_username": "",
    "smtp_password": "",
    "smtp_from": "",
    "smtp_from_name": "FileCodeBox",
    "smtp_use_tls": 1,
    "smtp_use_ssl": 0,
    "email_code_ttl_seconds": 600,
    "email_code_cooldown_seconds": 60,
    "email_code_daily_limit": 10,

    # ---------------- ip2region ----------------
    "ip2region_enabled": 1,
    "ip2region_auto_download": 1,
    # 留空时使用 data/ip2region.xdb
    "ip2region_xdb_path": "",
    # jsDelivr 在国内网络通常比 raw.githubusercontent.com 稳定。
    "ip2region_download_url": (
        "https://cdn.jsdelivr.net/gh/lionsoul2014/ip2region@master/"
        "data/ip2region_v4.xdb"
    ),
}


class Settings:
    def __init__(self, defaults=None):
        self.default_config = defaults or {}
        self.user_config = {}

    def __getattr__(self, attr):
        if attr in self.user_config:
            return self.user_config[attr]
        if attr in self.default_config:
            return self.default_config[attr]
        raise AttributeError(
            f"'{self.__class__.__name__}' object has no attribute '{attr}'"
        )

    def __setattr__(self, key, value):
        if key in ["default_config", "user_config"]:
            super().__setattr__(key, value)
        else:
            self.user_config[key] = value

    def unknown_keys(self, config: dict) -> list[str]:
        """Keys in `config` that DEFAULT_CONFIG does not define.

        Unknown keys silently fall through __getattr__ and crash later at the
        usage site; callers (refresh_settings) surface them at load time.
        """
        return sorted(k for k in config if k not in self.default_config)

    def items(self):
        return {**self.default_config, **self.user_config}.items()


settings = Settings(DEFAULT_CONFIG)
