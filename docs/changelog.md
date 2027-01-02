# Changelog

## 2.27.0 (2027-01-01)

### Features

* 控制台支持局部刷新：在管理界面或用户界面内切换左侧菜单时，只替换右侧内容区，侧栏与顶栏保持挂载；页面标题、顶部标题 / 副标题、导航高亮与「管理 / 用户」切换按钮状态同步更新，站点信息或账号信息变化时才重绘侧栏品牌与用户信息。
* 加载中、加载失败与页面不存在状态同样走局部渲染；切换「管理 / 用户」界面时仍按需整体重建外壳。

### Bug Fixes

* 修复控制台切换菜单后侧栏导航滚动位置被重置到顶部的问题，菜单项较多或窗口较矮时点击靠下的菜单不会再跳回顶部。

## 2.26.0 (2026-12-31)

### Features

* 管理端「文件管理」新增「用户昵称」列与责任人筛选（全部 / 管理员 / 游客 / 普通用户）：内置管理员显示当前管理员账号名，普通用户与管理员角色账号显示用户名，游客显示 `—`；关键词搜索同时匹配责任人、昵称 / 账号名、文件名与口令。
* 管理员角色的普通用户账号上传的文件在责任人列同样标记为「管理员」，并可被「管理员」筛选与搜索命中。
* 口令列改为可点击的口令徽标（尾部带复制图标），点击即可复制口令；操作列精简为未过期文件的「审查下载」与删除按钮。
* 新增管理员审查下载：未过期文件可直接下载原始文件或文本内容（文本按 `.txt` 下载），不计入取件次数、不扣减剩余取件次数、不产生取件记录；点击时重新校验文件状态，过期、次数用尽或已删除时拒绝下载。

### Bug Fixes

* 删除按钮与审查下载按钮改为 33×33 正方形图标按钮，与口令按钮等高，操作列不再因按钮宽度不一而错位。

## 2.25.0 (2026-12-29)

### Features

* 公开分享页新增「分享页说明」展示：取件页与发送页在卡片下方显示 `page_explain`，保留换行、空值隐藏；公开配置 `/api/v1/config` 同时提供 `page_explain` 与兼容字段 `explain`，管理端补充填写说明与文档。
* 站点公告支持安全 HTML：标题与正文分行显示，经 DOMPurify 白名单净化（段落、加粗、列表、链接、行内代码等，自动移除脚本与内联样式，链接新窗口打开并附带 `rel="noopener noreferrer"`），使用紧凑字号并将展示时长延长至 10 秒。
* 管理端人机验证的 WASM / HashWX 求解器地址默认填入 jsDelivr 可用地址（`@cap.js/wasm@latest`），支持修改，留空或清空自动回退默认；服务端公开配置与 CSP 同步放行默认来源。
* 上传前先预检人机验证：新增 `GET /captcha/precheck` 查询接口，发送页与控制台在提交上传前调用 `QingyuCaptcha.ensure('upload')`，若当前上传限频已触发则先弹出验证，验证通过后才真正开始上传，不再等上传进度跑完再弹窗重传。
* 预签名上传限频改为每次上传只计一次（在 init 创建会话时计数，代理 PUT / confirm 不再重复检查与计数），既避免一次上传扣两次配额，也消除临界值下上传中途被 423 打断的问题。

### Bug Fixes

* 修复发送页「发送文件」与「发送文本」两个分段按钮之间缺少间距、紧贴的问题。
* 修复安全验证弹窗内 Cap 验证组件不居中（组件内部固定 260px 宽度导致在 300px 区域内左偏）的问题，并微调分享页声明与上传卡片字号层级（声明 10.5px、上传提示 12.5px、说明 11px、图标 48px），长声明完整显示且不产生横向滚动。

## 2.24.0 (2026-12-28)

### Features

* 验证策略依赖联动：无已启用 OAuth 服务商时锁定 OAuth 登录 / 自动注册 / 按邮箱自动绑定开关并提示原因，后端拒绝显式开启并在管理配置、公开配置与概览中按实际可用性返回关闭；注册总开关、邮箱开关与密码登录（唯一登录方式）实时联动；STARTTLS 与 SSL 互斥；OAuth 新建服务商时 Client Secret 必填。
* 额度策略页在游客上传关闭 / 取件需要登录时禁用对应游客额度输入框并保留已存值；存储策略页分享时间上限随存储时间硬上限联动夹紧。
* 个人中心「第三方绑定」卡片重做：独立服务商行（首字标记、名称、状态、邮箱省略、操作按钮）、「已绑定 x / y」计数与「未配置服务商」空状态，修复徽标换行与布局错位，支持移动端与明暗主题。
* 首页右上角控制台入口恢复 `show_admin_addr` 显示门控；登录后目标统一为个人概览 `/console/#/user/overview`，未登录进入登录页并保留发送页 `?next=send`，站内导航到发送页时链接响应式更新。

### Bug Fixes

* 修复密码登录存储为关闭且没有其他登录方式时，无法在验证策略页重新开启的问题，并补充无可用登录方式提示。
* 修复 OAuth 服务商补丁在 Linux / Docker 构建中因 CRLF 行尾无法应用的问题，全部主题补丁保持 LF 且按 Dockerfile 顺序可应用并通过前端构建。

## 2.23.0 (2026-12-27)

### Features

* 管理端「站点配置」新增「额度策略」页面，分别设置游客额度与登录用户默认额度；双卡片布局展示每日上传 / 下载流量与次数、累计下载流量与存储空间，保存立即生效。
* 新增游客每日上传 / 下载流量与次数额度（`guest_daily_*`），按来源 IP 统计、IPv6 按 /64 合并、UTC+8 自然日重置；达到额度返回 `429 QUOTA_EXCEEDED` 并提示，不影响登录用户与管理员。
* 新增 `guest_daily_usage` 表记录游客每日用量并随启动自动迁移；游客额度采用原子预留与失败释放，并发请求不会超发，失败请求不消耗次数。
* 「验证策略」页移除配额区块，仅保留准入、注册、登录方式、会话与频率限制；文档补充游客与登录用户额度说明。

## 2.22.0 (2026-12-26)

### Features

* 管理端新增 GitHub Release 更新检测：进入后台自动检查 `qingyu-org/Share` 最新版本，发现新版本时显示符合站点风格、可关闭的轻量提示条；「系统配置 → 版本更新」支持手动检查与查看 Release。
* 更新检测服务端缓存 6 小时（失败 5 分钟），并发请求合并为一次上游检查，使用 `releases/latest` 重定向避免 GitHub API 匿名限流，失败静默降级不影响后台。
* 控制台默认入口改为个人页面「用户界面 → 用户概览」，管理员通过顶部「管理」切换后台；显式管理地址仍有效。

### Bug Fixes

* 更新检查共享请求支持等待者取消与发起者取消隔离，避免取消一个请求影响其他管理员或继续发起额外请求。
* 手动检查更新在 401 / 网络错误时显示明确 toast；自动检查使用静默鉴权模式，不会清除当前登录会话。
* 更新版本比较支持任意长度版本号与预发布数字标识；浏览器存储不可用时仍可关闭更新提示。

## 2.21.0 (2026-12-26)

### Features

* 管理端新增只读「存取日志」页面，汇总上传存储与下载取件记录（含 IP、文件与状态）；有效文件提供快捷下载，过期、次数用尽或已删除时按钮灰色禁用。
* 管理端菜单重组为运营概览、日志审计、站点配置、登录验证四组：站点外观合并站点信息 / 公开页外观 / 公告 / 页脚 / 自定义 CSS 与 JS；系统日志、存取日志、保存策略独立成页并移除顶部切换；访问控制与 IP黑名单拆分。
* 用户端菜单调整为「用户空间（用户概览、快捷上传、我的文件、操作日志）」与「个人中心（个人信息）」；操作日志仅展示本人操作（含 OAuth 绑定）。
* 存储策略新增 `storage_hard_days`（默认 60 天）存储文件时间硬上限；按次分享未下载也会在硬上限后清理；续期取消窗口 / 冷却，单次天数不超过硬上限，续期后硬上限从续期时刻重新计算并限制最终到期时间。
* 侧栏高而菜单少时不再拉伸菜单项；全局滚动条改为 6px 并跟随亮暗主题；管理概览存储进度条与下方卡片增加间距。

### Bug Fixes

* 启动迁移仅对缺少硬上限的旧文件执行 30 天裁剪并回填硬上限，不再缩短新版 60 天分享。
* 用户续期与管理端 extend_24h / extend_7d 共用硬上限校验，阻止连续续期提前叠加或超过硬上限。
* 存取日志记录不可变文件 ID，取件码复用后旧日志不再指向新文件；无文件 ID 的历史日志禁用快捷下载。
* 存取日志快捷下载改为点击时重新校验文件状态，过期 / 次数用尽 / 超硬上限 / 已删除均拒绝下载。
* 续期弹窗与存储策略表单按当前硬上限限制续期天数，调整硬上限时同步更新约束。
* 恢复用户文件重命名与续期弹窗；修复用户操作日志漏记本人 OAuth 绑定事件。

## 2.20.0 (2026-12-26)

### Features

* 用户账号改为永久有效：移除账号有效期、到期拦截与账号续期入口 / 接口 / 配置，迁移自动清除历史 `expire_at` 与续期时间；文件分享仍保持有限有效期、取件次数与文件续期。
* 邮箱认证开关默认关闭：`email_login_enabled`、`email_register_verify`、`email_code_login_enabled` 在 SMTP 未配置或未测试成功前强制关闭且拒绝开启；SMTP 失效时自动持久化关闭，公开配置返回生效值。
* 登录 / 注册页按钮与后台开关同步；内置管理员支持在用户界面个人信息中自助绑定 / 解绑 OAuth 账号，并可用绑定的第三方账号直接登录管理端。
* 管理端移除「个人信息」菜单，旧地址跳转到用户界面个人信息。
* 表格长内容省略并在悬停时显示完整内容浮层；时间、状态、大小、IP / 归属地、操作等关键列保持单行。
* 首页右上角按钮改为方块图标 + 文字样式（登录 / 控制台、语言、亮色 / 暗色）。
* 文件续期设置移至「存储介质 → 上传与取件策略」。

### Bug Fixes

* 修复并排输入框在单侧缺少说明文本或标签换行时的对齐问题。
* 修复侧边栏在较矮窗口与移动端抽屉中的溢出问题，导航区域独立滚动。
* 调整用户 / 管理列表的列布局，移除账号有效期与续期操作。
* 迁移校验 SMTP 验证签名时与运行时使用同一套配置解析与签名算法，避免旧字符串开关的差异。

## 2.19.0 (2026-12-25)

### Features

* 新增「站点定制」管理页：可配置自定义 CSS、自定义 JS（各最大 256 KB）、自定义备案号、自定义公网安备、自定义个人主页与个人博客页脚链接。
* 页脚链接按需显示：未填写不显示，全部留空不渲染页脚；公开页（首页、上传 / 取件页等）由服务端直接渲染页脚，适配亮暗主题。
* 自定义 CSS / JS 使用版本化地址 `/site/custom.css?v=<hash>`、`/site/custom.js?v=<hash>`：CSS 在 head 中先于首屏绘制阻塞加载，JS 以 defer 在页面脚本后加载；匹配版本返回长期 immutable 缓存，支持 ETag / 304，HTML 保持 no-cache。
* 仅配置自定义 CSS 时控制台 CSP 放宽 style-src / font-src 到 https:；script-src / connect-src 始终同源。新增 /console/?safe=1 安全恢复模式跳过自定义代码。
* 控制台与公开页默认字体改为纯系统字体栈，移除霞鹜文楷、Noto Sans SC、JetBrains Mono 等非系统候选。

### Bug Fixes

* 横向并列卡片统一拉伸到同排最高卡片高度（管理概览、个人信息、系统概览等）。
* 开关统一为胶囊轨道 + 圆形滑块并修正滑块居中。
* 超宽屏下控制台正文与顶部栏按 1500px 最大宽度在右侧主区域居中。
* 更新文档说明站点定制、页脚链接、缓存与字体行为。

## 2.18.0 (2026-12-25)

### Features

* 控制台布局与菜单重组：统一 16px 间距与控件高度；右上角新增亮暗主题切换并将「站点 / 退出」移至右上角；菜单统一四字命名并按运营总览、站点配置、登录验证、安全防护、系统信息、个人中心分组，`ip2region` 改为「地理解析」。
* 拆分站点配置、登录策略、邮件服务、三方接入、人机验证、访问控制、存储介质等独立设置页，旧路由自动跳转；修复滚动后顶部栏与页内导航被遮挡。
* 重新设计个人信息页（账号摘要 + 2×2 卡片布局）；管理员账号名与密码管理统一收口到个人中心，管理员身份始终绑定内置管理员账户。
* 新增系统信息页：系统概览展示版本、运行环境、SQLite、存储、ip2region、人机验证、日志清理状态与后台任务；日志审计支持类型 / 状态 / 关键词 / IP / 归属地 / 日期筛选。
* 审计日志默认保留 90 天（1-3650 天可配置），后台任务每小时分批清理超期日志；保存新周期后立即清理一次并持久化清理状态。
* 可选 Redis 集成：支持 `REDIS_URL` 等部署环境变量或后台配置，复用 `config:auth` / `config:public` / `ratelimit:*` 键；连接失败自动降级为进程内限流与无缓存，并在系统概览展示状态。
* 移除本地文件分享功能（后台入口、`/admin/local/*` 接口、服务逻辑、测试与文档）；旧版本地文件引用记录保留审计但立即标记过期并返回移除提示。
* 管理概览移除最近活动，近 7 天来源地区与存储概览等高对齐，更多使用标签与卡片展示。
* 文档补充新菜单路径、Redis 配置与 90 天日志保留说明。

### Bug Fixes

* 修复卡片零间距、上传页输入框与下拉框高度 / 基线未对齐、圆角样式与滚动吸顶遮挡问题。
* 修复用户操作记录页保留天数写死为 30 天、设置分表单保存可能覆盖未提交字段的问题。

## 2.17.0 (2026-12-25)

### Features

* 内置官方 ip2region IPv4 / IPv6 双库：每次构建自动下载最新 XDB 并嵌入程序，运行时无需联网下载；新增本地网络 / 保留地址归类与来源地区标签，修复 Reserved 与 IPv6 归属地展示。
* 限频后支持人机验证：可配置自托管 Cap 或极验 GeeTest v4，验证通过后仅重置当前触发限频的计数；控制台新增人机验证设置与 CSP 适配，验证卡片采用统一纸质风格。
* 公开页 2024 主题升级为手绘纸质风格：亮色 / 中性黑暗色统一、与登录后的控制台同步主题偏好、右上角控件统一高度、修复圆角边框与角落背景、取件码键盘收起与右对齐、发件与取件微动效。
* 取件码类型可在后台选择「数字 + 字母」或「纯数字」：生成、取件页输入校验与屏幕键盘字母切换均由该设置驱动，后端同步校验取件码格式。
* 注册默认关闭并说明前置条件：支持总开关、邮箱验证码注册与 OAuth 自动注册；新增注册频率限制配置。
* 控制台概览重新设计：近 7 天访问趋势、近 7 天来源地区、准入与防护状态、限频 / IP 黑名单 / 日志保留信息与存储概览；日志与文件列表增加 IP / 归属地标签。
* 支持编辑 WeAvatar 头像（留空回退为首字母）；仅保留 2024 主题，移除 2023 主题构建与选择。

### Bug Fixes

* 修复手动选择亮色主题时背景仍为暗色、点击「去登录」后控制台变黑，以及主题切换首次点击无效的问题。
* 修复圆角卡片角落背景外露、取件码键盘切换按钮多余箭头与对齐偏移。
* 修复注册入口缺少可用性提示、头像图片加载失败时 CSP 阻止回退等问题。

## 2.16.0 (2026-12-23)

### Features

* 管理后台新增「公告与存储」高级设置页：可维护站点公告、关键词、公开页背景/遮罩、robots.txt、公开页控制台入口、S3 / WebDAV / OneDrive / OpenDAL 存储后端配置以及 MCP Token 开关与接口地址。
* 管理员菜单分组更完整，公告外观、存储后端与 MCP 接入不再依赖旧主题后台。

## 2.15.0 (2026-12-23)


### Bug Fixes

* 主站登录、顶部控制台入口与旧主题后台路径统一跳转到新版控制台：管理员登录后直接进入带「管理 / 用户」切换的管理界面，普通用户进入用户界面；登录页同时提供 OAuth2.0 与邮箱认证入口。
* 主题构建产物中的前端版本号改为当前发布版本，不再显示上游前端 2.4.0 与旧提交号。

## 2.14.0 (2026-12-23)


### Features

* 控制台左上角新增管理员专属「管理 / 用户」切换按钮并分别记忆路由；普通用户不可见且无法访问管理端。
* 完善用户设置：账号续期、邮箱验证码重置密码入口、退出全部设备；用户可重命名、续期与删除自己上传的文件。
* 登录/注册页提供 OAuth2.0 与邮箱注册、邮箱验证码登录按钮；SMTP 必须配置并通过测试成功后才允许启用邮箱认证，修改 SMTP 后自动挂起直至重新测试。
* 统一品牌为中文「清羽分享」/ 英文「QingyuShare」，清理 FileCodeBox 与上游品牌残留，并在 Docker 主题构建后自动改写主题品牌。

### Bug Fixes

* 密码校验拒绝空白字符；配置更新全程串行化，修复并发配置覆盖与 SMTP 测试状态竞态。
* 会话重置改为原子递增 `token_version`；修复 S3 文本分享重命名后链接失效的问题。

## 2.13.0 (2026-12-22)


### Features

* 禁用永久分享与近似无限下载，新增 100 次 / 30 天硬上限与旧数据迁移收紧；账号与文件续期加入密码复验、窗口、冷却与绝对上限，Cookie 与 JWT 严格执行会话有效期。
* 新增持久化 IP 失败自动拉黑、管理后台 IP / CIDR 黑名单维护与可配置频率限制。
* 管理员可配置默认过期方式 / 数值、文件续期默认天数、未完成上传保留时长与频率限制；修复用户默认有效期及管理员个人空间用量与文件归属。
* 管理后台文件管理支持按责任人搜索；控制台新增左上角「管理 / 用户」切换按钮与路由记忆，并完善个人与管理页面。

### Bug Fixes

* 修复旧分享升级后仍可超过新上限、管理员续期以当前时间滚动延长、成功取件预览间接触发 IP 封禁、预签名上传保留时长不生效及管理员生命周期下载统计为零等问题。
* 修复内置管理员会话在缩短有效期后仍按旧有效期使用的问题，并统一默认配置规范化逻辑。

## 2.12.0 (2026-12-22)

### Features

* 增加文件内容去重与 `ref_cnt` 引用计数：普通、分片、预签名代理 / 直传上传均复用相同内容对象，删除或过期仅在最后一份引用消失时清理物理文件。
* 主站登录页支持用户名 / 邮箱 + 密码统一登录，普通用户登录后可上传，管理员与普通用户权限边界分离。
* 重新设计首次初始化页面与初始化成功页，统一响应式布局并在成功页展示管理员账号。
* 新增清羽分享品牌图标，用于文档站、控制台与主题界面；重写中英文 README。

### Bug Fixes

* 修复初始化后主站只显示密码输入框导致普通用户无法登录的问题。
* 修复初始化账号区块过窄、与高级设置宽度不一致的布局问题。
* 加固邮箱验证码原子消费、游客分片会话隔离与跨用户 / 管理接口越权回归测试。

## [2.9.4](https://github.com/qingyu-org/Share/compare/v2.9.3...v2.9.4) (2026-12-11)


### Bug Fixes

* honor the exact file size limit for chunked uploads ([#577](https://github.com/qingyu-org/Share/issues/577)) ([95f99fa](https://github.com/qingyu-org/Share/commit/95f99fa6b9aca66ee928388424ab62d9d1ce3aeb))

## [2.9.3](https://github.com/qingyu-org/Share/compare/v2.9.2...v2.9.3) (2026-12-10)


### Bug Fixes

* **docker:** fail image builds when dependency setup fails ([#572](https://github.com/qingyu-org/Share/issues/572)) ([eb6f31b](https://github.com/qingyu-org/Share/commit/eb6f31b72deee20a11b56294839530cbea518a65))

## [2.9.2](https://github.com/qingyu-org/Share/compare/v2.9.1...v2.9.2) (2026-12-10)


### Bug Fixes

* **docker:** build frontend themes with Node 24 LTS ([#570](https://github.com/qingyu-org/Share/issues/570)) ([9eef5d4](https://github.com/qingyu-org/Share/commit/9eef5d4307fab03467ccc8513eb0a0cdcbc17d48))

## [2.9.1](https://github.com/qingyu-org/Share/compare/v2.9.0...v2.9.1) (2026-12-10)


### Bug Fixes

* show complete share expiration limit in errors ([#573](https://github.com/qingyu-org/Share/issues/573)) ([cc0971f](https://github.com/qingyu-org/Share/commit/cc0971f9dd5d693cc8c8e13f0d89aacf4dfbe69a))

## [2.9.0](https://github.com/qingyu-org/Share/compare/v2.8.5...v2.9.0) (2026-11-16)


### Features

* expose background in public config for 2024 theme ([#546](https://github.com/qingyu-org/Share/issues/546)) ([f9cc16c](https://github.com/qingyu-org/Share/commit/f9cc16c805757dc4dcf198456f4a5e84922b9b8f))

## [2.8.5](https://github.com/qingyu-org/Share/compare/v2.8.4...v2.8.5) (2026-10-27)


### Bug Fixes

* resolve OSS chunk cleanup and legacy download issues ([381a539](https://github.com/qingyu-org/Share/commit/381a539c92ba85681a1e820a4150fff17984147a))

## [2.8.4](https://github.com/qingyu-org/Share/compare/v2.8.3...v2.8.4) (2026-10-25)


### Performance Improvements

* **db:** tune SQLite connection pragmas for small VPS ([2073f9b](https://github.com/qingyu-org/Share/commit/2073f9ba4b6d17e2a9c81832c7d77468e9a15814))
* **db:** tune SQLite connection pragmas for small VPS ([ec714dc](https://github.com/qingyu-org/Share/commit/ec714dcd6fec2dc2097d05a250ea3962d01d66aa))
* **rate-limit:** bound tracked IPs and use monotonic clock ([496a713](https://github.com/qingyu-org/Share/commit/496a7139bdb2cdac7f516986b613715a693fff13))
* **startup:** drop duplicate Tortoise init, keep ORM exception handlers ([4f141ee](https://github.com/qingyu-org/Share/commit/4f141eeb4940311ad6dcfe2bc11650fa505f825b))
* **web:** cache rendered index.html and add theme asset cache headers ([5b5d70c](https://github.com/qingyu-org/Share/commit/5b5d70c3b7eb3b8efb3d77d731c860e88d1e7a92))

## [2.8.3](https://github.com/qingyu-org/Share/compare/v2.8.2...v2.8.3) (2026-10-10)


### Bug Fixes

* remove HTML preview endpoint ([65f4929](https://github.com/qingyu-org/Share/commit/65f4929d405408e1c9e58127e0097f8b78b1819f))

## [2.8.2](https://github.com/qingyu-org/Share/compare/v2.8.1...v2.8.2) (2026-10-10)


### Bug Fixes

* type MCP protocol results ([da374b4](https://github.com/qingyu-org/Share/commit/da374b459537ee079e1d03da121a935c8fb18f0e))

## [2.8.1](https://github.com/qingyu-org/Share/compare/v2.8.0...v2.8.1) (2026-10-10)


### Bug Fixes

* restore lint and Docker theme build ([2f5eab1](https://github.com/qingyu-org/Share/commit/2f5eab18b1ab28fcb4f416248076ce574998d718))

## [2.8.0](https://github.com/qingyu-org/Share/compare/v2.7.1...v2.8.0) (2026-10-10)


### Features

* add MCP quick share and safe HTML preview ([63e72c1](https://github.com/qingyu-org/Share/commit/63e72c145576d169265e4fa8cf373e33531a06a0))

## [2.7.1](https://github.com/qingyu-org/Share/compare/v2.7.0...v2.7.1) (2026-09-19)


### Bug Fixes

* keep Docker as root, close s3_hostname SSRF, unbreak 404 tests ([031d300](https://github.com/qingyu-org/Share/commit/031d300caea99117e82b3bddc3e5d0532cf3efa6))

## [2.7.0](https://github.com/qingyu-org/Share/compare/v2.6.1...v2.7.0) (2026-09-16)


### Features

* mint extract codes from data/local without re-upload ([93a30a2](https://github.com/qingyu-org/Share/commit/93a30a257cc5b0ee23a374521e1e12602c3959da))

## [2.6.1](https://github.com/qingyu-org/Share/compare/v2.6.0...v2.6.1) (2026-09-14)


### Bug Fixes

* don't let a legacy background value block settings saves ([eb2db8f](https://github.com/qingyu-org/Share/commit/eb2db8f507e3198e0ae45b976bdd90eab2f7d1ed))
* 存量 background 值不再阻塞后台设置保存（[#514](https://github.com/qingyu-org/Share/issues/514) 升级回归） ([0d82fbe](https://github.com/qingyu-org/Share/commit/0d82fbe26ad06ca77af7b2b5aa05f514e8362295))

## [2.6.0](https://github.com/qingyu-org/Share/compare/v2.5.6...v2.6.0) (2026-09-14)


### Features

* declare missing config keys (opendal_scheme, chunk_expire_hours) and add config schema guard ([c5d525d](https://github.com/qingyu-org/Share/commit/c5d525df08bb9534d1efb3ab5ff9357b52240fe9))
* rename all config keys to snake_case with DB migration 007 ([5121db6](https://github.com/qingyu-org/Share/commit/5121db6edcdac57318d058e28d7249efb9ea4d03))
* upgrade password hashing to memory-hard scrypt with transparent rehash ([443cfe7](https://github.com/qingyu-org/Share/commit/443cfe7472693bb954845f4cc4ac77e3abfcbd23))


### Bug Fixes

* FileCodes.expired_count defaults to -1 (time-based) instead of instantly-expired 0 (D4) ([3c93718](https://github.com/qingyu-org/Share/commit/3c93718d4b2f3a8e93978c7eb7a4a3b2553b0855))
* save_file accepts plain binary streams; repair admin local file share (D2) ([bb95017](https://github.com/qingyu-org/Share/commit/bb95017aa398e80e5eca512aa9a330aaeeceb364))
* serialize KeyValue JSON read-modify-write sections behind a process lock (D5) ([0038636](https://github.com/qingyu-org/Share/commit/0038636a2a5fc8e73f944c38789dce8de0354c3a))
* snake_case the public config contract (D7 follow-up) ([800bac0](https://github.com/qingyu-org/Share/commit/800bac01285dd6eb827e28460996997dbb80e2c3))
* validate background config as http(s) URL to close CSS quote-breakout in 2023 theme ([4cab625](https://github.com/qingyu-org/Share/commit/4cab625d5ab2fe5921f8f621ebe015623afb6fb8))


### Performance Improvements

* cache settings refresh behind a 2s TTL, force refresh on write paths (D6) ([61d72ab](https://github.com/qingyu-org/Share/commit/61d72ab6ccba5df121945ef825de2967c45888b4))
* dashboard counters and storage quota use SQL aggregation (D3) ([baecebd](https://github.com/qingyu-org/Share/commit/baecebd81efc9677acac29d5335e281d6bb5a252))
* make is_config_initialized cheap — no scrypt on the per-request probe (D1) ([ec424dd](https://github.com/qingyu-org/Share/commit/ec424dd9093d94b69ec3a118f321cd1f85c7dd54))

## [2.5.6](https://github.com/qingyu-org/Share/compare/v2.5.5...v2.5.6) (2026-09-01)


### Bug Fixes

* **logging:** reduce production log noise ([5537f56](https://github.com/qingyu-org/Share/commit/5537f56b884a15eda015665c67c3f8469e4e9d89))

## [2.5.5](https://github.com/qingyu-org/Share/compare/v2.5.4...v2.5.5) (2026-08-29)


### Bug Fixes

* **chunk-upload:** persist sanitized filenames ([da1dd06](https://github.com/qingyu-org/Share/commit/da1dd066551cc7cc9a631a0c982b5675bd4b1967))
* harden chunk upload filename metadata ([5a7195c](https://github.com/qingyu-org/Share/commit/5a7195c5c7d1028500b0e363c6b47130d260e11c))
* sanitize chunk upload file_name to prevent path traversal ([cebac32](https://github.com/qingyu-org/Share/commit/cebac32145f948bfca7c44c663a0bcdcd9c56830))

## [2.5.4](https://github.com/qingyu-org/Share/compare/v2.5.3...v2.5.4) (2026-07-23)


### Bug Fixes

* run Docker as root for volume compatibility ([fbcd4a5](https://github.com/qingyu-org/Share/commit/fbcd4a5b2b788cdfc8e86d920f9c5a7299dc839a))
* run Docker image as root for data volume compatibility ([fc0cbeb](https://github.com/qingyu-org/Share/commit/fc0cbeb4f0c7485d2e7abc0501a5fd9b1456cc22))

## [2.5.3](https://github.com/qingyu-org/Share/compare/v2.5.2...v2.5.3) (2026-07-23)


### Bug Fixes

* add magic-byte checks, login rate limits, and non-root Docker ([eda0a31](https://github.com/qingyu-org/Share/commit/eda0a3127ab562b6a2cf828c0df4a93933c44526))
* magic-byte file checks, admin login rate limit, non-root Docker ([0ee2f04](https://github.com/qingyu-org/Share/commit/0ee2f046dd057fecceaee1059d72d67de3038f19))

## [2.5.2](https://github.com/qingyu-org/Share/compare/v2.5.1...v2.5.2) (2026-07-23)


### Bug Fixes

* harden share expiry, download token, quota SQL, and CORS ([ae77026](https://github.com/qingyu-org/Share/commit/ae7702603a99dc77b9b48e78746058b2a74b0bf5))
* harden share expiry, download token, quota SQL, and CORS ([a41693f](https://github.com/qingyu-org/Share/commit/a41693f90ded0234e0883c399254319bef04924a))

## [2.5.1](https://github.com/qingyu-org/Share/compare/v2.5.0...v2.5.1) (2026-07-21)


### Bug Fixes

* patch CVE dependencies and path traversal risks ([00f3abd](https://github.com/qingyu-org/Share/commit/00f3abd3b20fe2344e4dbf8d53714773e23a1050))

## [2.5.0](https://github.com/qingyu-org/Share/compare/v2.4.0...v2.5.0) (2026-07-11)


### Features

* add global storage capacity limit ([818dd47](https://github.com/qingyu-org/Share/commit/818dd47b2a4136d4b0d68b2484ac2d01a7ae6a3c))
* automate version releases ([ee8f908](https://github.com/qingyu-org/Share/commit/ee8f9082ab59418a4a7721a05fc358215230981f))
* configure admin session lifetime ([#484](https://github.com/qingyu-org/Share/issues/484)) ([93ff291](https://github.com/qingyu-org/Share/commit/93ff291366aaac9d04c5259d3ecf01b20aed3fd0))


### Bug Fixes

* build frontend on native Docker platform ([2c51384](https://github.com/qingyu-org/Share/commit/2c51384c80a9ff3f4eb98eb876759b8949dfae89))
* harden automated release workflow ([46883c9](https://github.com/qingyu-org/Share/commit/46883c90ff52894631fe53bbd9b9c4100a7b27f1))
* harden share retrieval and admin visibility ([#482](https://github.com/qingyu-org/Share/issues/482), [#480](https://github.com/qingyu-org/Share/issues/480)) ([8d7d856](https://github.com/qingyu-org/Share/commit/8d7d856c62d73badd0797eb4daec8d2ff10a403a))
* resolve docs dependency audit warnings ([36300ef](https://github.com/qingyu-org/Share/commit/36300ef54ee09081a6cf6a5fe4e69cee7aad0162))

## [Unreleased]

### Added

- 增加全局存储容量上限配置，并对普通上传、分片上传、预签名直传和后台文件分享统一执行并发安全的容量预留。
- 增加存储预留迁移及过期上传清理，失败、取消或过期的上传会释放预留容量。
