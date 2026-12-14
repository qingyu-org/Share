# @Time    : 2023/8/13 20:43
# @Author  : Lan
# @File    : models.py
# @Software: PyCharm

from typing import Any

from tortoise.models import Model
from tortoise.contrib.pydantic import pydantic_model_creator

from tortoise import fields, models
from core.utils import get_now


class FileCodes(models.Model):
    id = fields.IntField(pk=True)
    code = fields.CharField(max_length=255, unique=True, index=True)
    prefix = fields.CharField(max_length=255, default="")
    suffix = fields.CharField(max_length=255, default="")
    uuid_file_name = fields.CharField(max_length=255, null=True)
    file_path = fields.CharField(max_length=255, null=True)
    # 分享归属：登录用户上传时记录；游客上传为 NULL。管理员上传记 0。
    owner_id = fields.IntField(null=True, index=True)
    size = fields.BigIntField(default=0)
    text = fields.TextField(null=True)
    # 过期扫描与后台过期统计的高频过滤列
    expired_at = fields.DatetimeField(null=True, index=True)
    # -1 = 时间式（看 expired_at），<=0 的 0 = 次数耗尽。默认 -1 而非 0：
    # 0 语义是"次数已用完即过期"，忘传该字段的创建路径会得到立即过期的记录。
    expired_count = fields.IntField(default=-1)
    used_count = fields.IntField(default=0)
    # 后台默认按创建时间倒序、今日/昨日统计均落在该列
    created_at = fields.DatetimeField(auto_now_add=True, index=True)
    file_hash = fields.CharField(max_length=64, null=True)
    is_chunked = fields.BooleanField(default=False)
    upload_id = fields.CharField(max_length=36, null=True)

    async def is_expired(self):
        if self.expired_at is None:
            return False
        if self.expired_at and self.expired_count < 0:
            return self.expired_at < await get_now()
        return self.expired_count <= 0

    async def get_file_path(self):
        return f"{self.file_path}/{self.uuid_file_name}"


class UploadChunk(models.Model):
    id = fields.IntField(pk=True)
    # 上传会话/分片查询始终同时带 upload_id；复合索引前缀已覆盖仅按 upload_id
    # 的删除与清理查询，单列索引会造成重复。
    upload_id = fields.CharField(max_length=36)
    chunk_index = fields.IntField()
    chunk_hash = fields.CharField(max_length=64)
    total_chunks = fields.IntField()
    file_size = fields.BigIntField()
    chunk_size = fields.IntField()
    file_name = fields.CharField(max_length=255)
    save_path = fields.CharField(max_length=512, null=True)
    # 上传会话归属，用于分片完成时把分享归到正确用户。
    owner_id = fields.IntField(null=True, index=True)
    created_at = fields.DatetimeField(auto_now_add=True)
    completed = fields.BooleanField(default=False)

    class Meta:
        indexes = [("upload_id", "chunk_index")]


class KeyValue(Model):
    # 与 FileCodes 保持同一风格：类属性不写值注解（等号右侧的 Field 描述符
    # 才是类级真身；实例级由 tortoise 运行时给出对应 Python 值）
    id = fields.IntField(pk=True)
    key = fields.CharField(max_length=255, description="键", index=True, unique=True)
    # JSONField 实际承载 dict/list（如 settings 配置）
    value: Any = fields.JSONField(description="值", null=True)
    created_at = fields.DatetimeField(auto_now_add=True, description="创建时间")


class PresignUploadSession(models.Model):
    """预签名上传会话模型"""

    id = fields.IntField(pk=True)
    upload_id = fields.CharField(max_length=36, unique=True, index=True)
    file_name = fields.CharField(max_length=255)
    file_size = fields.BigIntField()
    save_path = fields.CharField(max_length=512)
    mode = fields.CharField(max_length=10)  # "direct" 或 "proxy"
    owner_id = fields.IntField(null=True, index=True)
    expire_value = fields.IntField(default=1)
    expire_style = fields.CharField(max_length=20, default="day")
    created_at = fields.DatetimeField(auto_now_add=True)
    expires_at = fields.DatetimeField()  # 会话过期时间

    async def is_expired(self):
        """检查会话是否已过期"""
        return self.expires_at < await get_now()


class StorageReservation(models.Model):
    """尚未写入 FileCodes 的上传容量预留。"""

    id = fields.IntField(pk=True)
    token = fields.CharField(max_length=64, unique=True, index=True)
    size = fields.BigIntField()
    expires_at = fields.DatetimeField(index=True)
    # 登录用户的预留在站点总容量之外还要计入其个人存储上限。
    owner_id = fields.IntField(null=True, index=True)


# ============================================================================
# 账户 / 权限 / 审计
#
# 设计约定：
# - 管理员口令仍以 settings.admin_token 为唯一来源（兼容初始化向导与旧版
#   管理端），管理员在用户表中的虚拟 id 为 0，不落库。
# - 普通用户口令使用 core.utils.hash_password（scrypt）。
# - 配额 NULL 表示跟随全局默认值，0 表示不限制，>0 表示具体值。
# - 所有时间统一走 core.utils.get_now()（UTC+8）。
# ============================================================================


class User(models.Model):
    id = fields.IntField(pk=True)
    username = fields.CharField(max_length=64, unique=True, index=True)
    email = fields.CharField(max_length=255, null=True, unique=True, index=True)
    # OAuth-only 账号可以为空
    password_hash = fields.CharField(max_length=255, null=True)
    role = fields.CharField(max_length=16, default="user", index=True)
    status = fields.CharField(max_length=16, default="active", index=True)
    must_change_password = fields.BooleanField(default=False)
    # 账号到期时间；NULL 表示永不过期
    expire_at = fields.DatetimeField(null=True, index=True)
    # 每日配额覆盖值：NULL=跟随全局，0=不限制，>0=具体值
    daily_upload_bytes = fields.BigIntField(null=True)
    daily_download_bytes = fields.BigIntField(null=True)
    daily_upload_count = fields.IntField(null=True)
    daily_download_count = fields.IntField(null=True)
    # 累计上限：NULL=跟随全局，0=不限制，>0=具体字节数
    download_bytes_limit = fields.BigIntField(null=True)
    storage_bytes_limit = fields.BigIntField(null=True)
    upload_bytes_total = fields.BigIntField(default=0)
    download_bytes_total = fields.BigIntField(default=0)
    upload_count_total = fields.BigIntField(default=0)
    download_count_total = fields.BigIntField(default=0)
    # 修改密码/禁用/管理员强制下线时自增，使旧 JWT 立即失效
    token_version = fields.IntField(default=0)
    # 连续密码错误次数与临时锁定时间（跨进程生效，重启不清零）
    failed_login_count = fields.IntField(default=0)
    locked_until = fields.DatetimeField(null=True)
    remark = fields.CharField(max_length=500, null=True)
    created_at = fields.DatetimeField(auto_now_add=True, index=True)
    updated_at = fields.DatetimeField(auto_now=True)
    last_login_at = fields.DatetimeField(null=True)
    last_login_ip = fields.CharField(max_length=64, null=True)
    last_login_region = fields.CharField(max_length=255, null=True)
    register_ip = fields.CharField(max_length=64, null=True)
    register_region = fields.CharField(max_length=255, null=True)

    class Meta:
        table = "app_users"


class DailyUsage(models.Model):
    """按用户 + 自然日累计的上传/下载用量（配额判断依据）。"""

    id = fields.IntField(pk=True)
    user_id = fields.IntField(index=True)
    day = fields.DateField(index=True)
    upload_bytes = fields.BigIntField(default=0)
    download_bytes = fields.BigIntField(default=0)
    upload_count = fields.IntField(default=0)
    download_count = fields.IntField(default=0)

    class Meta:
        table = "daily_usage"
        unique_together = (("user_id", "day"),)


class AccessLog(models.Model):
    """统一审计日志：上传、下载、登录、注册、续期和管理操作。

    只保留最近 N 天（配置项 log_retention_days，默认 30），由后台任务清理。
    """

    id = fields.IntField(pk=True)
    kind = fields.CharField(max_length=24, index=True)
    user_id = fields.IntField(null=True, index=True)
    username = fields.CharField(max_length=64, null=True, index=True)
    file_code = fields.CharField(max_length=255, null=True, index=True)
    file_name = fields.CharField(max_length=255, null=True)
    file_size = fields.BigIntField(default=0)
    file_type = fields.CharField(max_length=32, null=True)
    ip = fields.CharField(max_length=64, null=True, index=True)
    region = fields.CharField(max_length=255, null=True)
    user_agent = fields.CharField(max_length=255, null=True)
    status = fields.CharField(max_length=16, default="ok")
    detail = fields.CharField(max_length=1000, null=True)
    created_at = fields.DatetimeField(auto_now_add=True, index=True)

    class Meta:
        table = "access_logs"


class EmailCode(models.Model):
    id = fields.IntField(pk=True)
    email = fields.CharField(max_length=255, index=True)
    code_hash = fields.CharField(max_length=128)
    purpose = fields.CharField(max_length=24, default="register", index=True)
    expires_at = fields.DatetimeField(index=True)
    used = fields.BooleanField(default=False)
    attempts = fields.IntField(default=0)
    ip = fields.CharField(max_length=64, null=True)
    created_at = fields.DatetimeField(auto_now_add=True, index=True)

    class Meta:
        table = "email_codes"


class OAuthProvider(models.Model):
    id = fields.IntField(pk=True)
    slug = fields.CharField(max_length=32, unique=True, index=True)
    name = fields.CharField(max_length=64)
    enabled = fields.BooleanField(default=False)
    client_id = fields.CharField(max_length=255, default="")
    client_secret = fields.CharField(max_length=512, default="")
    auth_url = fields.CharField(max_length=512, default="")
    token_url = fields.CharField(max_length=512, default="")
    userinfo_url = fields.CharField(max_length=512, default="")
    scopes = fields.CharField(max_length=255, default="openid profile email")
    # 用户信息字段映射，默认兼容 OIDC / GitHub / 常见 SSO
    id_field = fields.CharField(max_length=64, default="sub")
    email_field = fields.CharField(max_length=64, default="email")
    name_field = fields.CharField(max_length=64, default="name")
    created_at = fields.DatetimeField(auto_now_add=True)
    updated_at = fields.DatetimeField(auto_now=True)

    class Meta:
        table = "oauth_providers"


class OAuthAccount(models.Model):
    id = fields.IntField(pk=True)
    provider_id = fields.IntField(index=True)
    subject = fields.CharField(max_length=255, index=True)
    user_id = fields.IntField(index=True)
    email = fields.CharField(max_length=255, null=True)
    created_at = fields.DatetimeField(auto_now_add=True)

    class Meta:
        table = "oauth_accounts"
        unique_together = (("provider_id", "subject"),)


class OAuthState(models.Model):
    id = fields.IntField(pk=True)
    state = fields.CharField(max_length=128, unique=True, index=True)
    provider_id = fields.IntField(index=True)
    mode = fields.CharField(max_length=16, default="login")
    user_id = fields.IntField(null=True)
    expires_at = fields.DatetimeField(index=True)
    created_at = fields.DatetimeField(auto_now_add=True)

    class Meta:
        table = "oauth_states"


class AuthTicket(models.Model):
    """OAuth 回调的一次性票据：避免把长期 JWT 放进浏览器地址栏。"""

    id = fields.IntField(pk=True)
    ticket_hash = fields.CharField(max_length=128, unique=True, index=True)
    user_id = fields.IntField(index=True)
    expires_at = fields.DatetimeField(index=True)
    used = fields.BooleanField(default=False)
    created_at = fields.DatetimeField(auto_now_add=True)

    class Meta:
        table = "auth_tickets"


file_codes_pydantic = pydantic_model_creator(FileCodes, name="FileCodes")
upload_chunk_pydantic = pydantic_model_creator(UploadChunk, name="UploadChunk")
key_value_pydantic = pydantic_model_creator(KeyValue, name="KeyValue")
presign_upload_session_pydantic = pydantic_model_creator(
    PresignUploadSession, name="PresignUploadSession"
)
