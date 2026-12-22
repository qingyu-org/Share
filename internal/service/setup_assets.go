package service

const setupPageTemplate = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>初始化 {{.SiteName}}</title>
  <style>
    :root {
      color-scheme: light;
      --bg: #f5f5f7;
      --panel: rgba(255, 255, 255, .86);
      --panel-strong: rgba(255, 255, 255, .96);
      --text: #18181b;
      --muted: #71717a;
      --line: rgba(228, 228, 231, .9);
      --line-strong: rgba(212, 212, 216, .95);
      --primary: #18181b;
      --primary-soft: #f4f4f5;
      --danger-bg: #fef2f2;
      --danger: #b91c1c;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      min-height: 100vh;
      padding: clamp(20px, 5vh, 48px) 16px;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "Microsoft YaHei", "PingFang SC", sans-serif;
      background:
        radial-gradient(circle at 100% 0%, rgba(37, 99, 235, .08), transparent 32rem),
        radial-gradient(circle at 0% 100%, rgba(24, 24, 27, .06), transparent 28rem),
        var(--bg);
      color: var(--text);
    }
    button:focus-visible, summary:focus-visible, .check:focus-within {
      outline: 2px solid #2563eb;
      outline-offset: 2px;
    }
    main {
      width: min(100%, 900px);
      margin: 0 auto;
      padding: 18px;
      border: 1px solid rgba(255, 255, 255, .8);
      border-radius: 22px;
      background: rgba(255, 255, 255, .62);
      box-shadow: 0 22px 70px -34px rgba(24, 24, 27, .32);
      backdrop-filter: blur(22px);
    }
    .setup-header {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 16px;
      padding: 6px 6px 16px;
    }
    .brand-mark {
      flex: 0 0 auto;
      width: 42px;
      height: 42px;
      display: grid;
      place-items: center;
      overflow: hidden;
      border-radius: 14px;
      background: #18181b;
      color: #fff;
      font-weight: 800;
      letter-spacing: 0;
      box-shadow: 0 16px 34px -14px rgba(24, 24, 27, .42);
    }
    .brand-mark img { width: 100%; height: 100%; display: block; object-fit: cover; }
    .title-wrap {
      min-width: 0;
      display: flex;
      align-items: center;
      gap: 12px;
    }
    h1 {
      margin: 0;
      font-size: 22px;
      line-height: 1.25;
      letter-spacing: 0;
      font-weight: 750;
    }
    p {
      margin: 3px 0 0;
      color: var(--muted);
      line-height: 1.45;
      font-size: 13px;
    }
    form {
      margin: 0;
      padding: 16px;
      border: 1px solid var(--line);
      border-radius: 18px;
      background: var(--panel);
    }
    .basic-panel {
      padding: 16px;
      border-radius: 14px;
    }
    .panel-heading {
      display: flex;
      align-items: flex-start;
      justify-content: space-between;
      gap: 12px;
      margin-bottom: 10px;
    }
    .panel-heading h2 {
      margin: 0;
      font-size: 15px;
      line-height: 1.35;
      font-weight: 750;
    }
    .panel-heading p {
      margin-top: 3px;
      font-size: 12.5px;
    }
    .tag {
      flex: 0 0 auto;
      margin-top: 1px;
      padding: 3px 9px;
      border: 1px solid var(--line);
      border-radius: 999px;
      color: var(--muted);
      font-size: 11px;
      font-weight: 650;
      line-height: 1.4;
    }
    .form-grid {
      display: grid;
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 2px 14px;
    }
    .field { min-width: 0; }
    .panel-grid {
      display: grid;
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 12px;
    }
    .panel {
      min-width: 0;
      padding: 14px;
      border: 1px solid var(--line);
      border-radius: 14px;
      background: rgba(255, 255, 255, .68);
    }
    .panel-wide {
      grid-column: 1 / -1;
      display: grid;
      grid-template-columns: minmax(0, 1.3fr) minmax(0, .9fr);
      gap: 16px;
      align-items: start;
    }
    .panel-title {
      margin: 0 0 2px;
      color: #18181b;
      font-size: 13px;
      font-weight: 760;
    }
    label {
      display: block;
      margin: 8px 0 5px;
      font-weight: 650;
      font-size: 12px;
      color: #3f3f46;
    }
    input, select {
      width: 100%;
      height: 34px;
      border: 1px solid var(--line);
      border-radius: 10px;
      padding: 0 10px;
      font: inherit;
      color: var(--text);
      outline: none;
      background: rgba(255, 255, 255, .84);
      transition: border-color .2s ease, box-shadow .2s ease, background-color .2s ease;
    }
    input:focus, select:focus {
      border-color: #a1a1aa;
      background: #fff;
      box-shadow: 0 10px 22px -12px rgba(24, 24, 27, .2), 0 0 0 3px rgba(24, 24, 27, .06);
    }
    .grid {
      display: grid;
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 6px 12px;
    }
    .full { grid-column: 1 / -1; }
    .span-2 { grid-column: span 2; }
    .row {
      display: grid;
      grid-template-columns: minmax(0, 1fr) 88px;
      gap: 8px;
    }
    .checks {
      display: flex;
      flex-wrap: wrap;
      gap: 8px;
      margin-top: 5px;
    }
    .check {
      display: flex;
      align-items: center;
      gap: 8px;
      min-height: 36px;
      margin: 0;
      padding: 0 9px;
      border: 1px solid var(--line);
      border-radius: 10px;
      font-weight: 550;
      font-size: 13px;
      color: var(--text);
      white-space: nowrap;
      background: rgba(255, 255, 255, .72);
      transition: border-color .2s ease, background-color .2s ease, box-shadow .2s ease;
    }
    .check:hover {
      border-color: var(--line-strong);
      background: #fff;
      box-shadow: 0 8px 20px -8px rgba(0, 0, 0, .1);
    }
    .check input {
      width: 16px;
      height: 16px;
      padding: 0;
      box-shadow: none;
    }
    .section-title {
      display: none;
    }
    .help {
      margin: 4px 0 0;
      font-size: 12px;
      color: var(--muted);
    }
    .alert {
      margin-bottom: 8px;
      padding: 9px 12px;
      border-radius: 12px;
      background: var(--danger-bg);
      color: var(--danger);
      font-size: 13px;
    }
    button {
      width: 100%;
      height: 38px;
      margin-top: 12px;
      border: 0;
      border-radius: 12px;
      background: var(--primary);
      color: white;
      font: inherit;
      font-weight: 700;
      cursor: pointer;
      box-shadow: 0 16px 34px -14px rgba(24, 24, 27, .42);
      transition: background-color .2s ease, box-shadow .2s ease;
    }
    button:hover {
      background: #27272a;
      box-shadow: 0 16px 34px -14px rgba(24, 24, 27, .56);
    }
    .hint {
      margin-top: 8px;
      margin-bottom: 0;
      font-size: 12px;
    }
    .compact-help {
      display: inline;
      margin-left: 6px;
      color: var(--muted);
      font-weight: 500;
      font-size: 12px;
    }
    .topline {
      display: none;
    }
    .badge {
      min-height: 26px;
      display: inline-flex;
      align-items: center;
      padding: 0 10px;
      border: 1px solid var(--line);
      border-radius: 999px;
      background: rgba(255, 255, 255, .76);
      color: #52525b;
      font-size: 12px;
      font-weight: 650;
      white-space: nowrap;
    }
    .advanced {
      margin-top: 12px;
      padding: 0 16px;
      border: 1px solid var(--line);
      border-radius: 16px;
      background: rgba(255, 255, 255, .6);
    }
    .advanced summary {
      display: flex;
      align-items: center;
      gap: 10px;
      padding: 14px 2px;
      font-size: 13px;
      cursor: pointer;
      list-style: none;
    }
    .advanced summary::-webkit-details-marker { display: none; }
    .summary-title {
      flex: 0 0 auto;
      color: #3f3f46;
      font-weight: 700;
    }
    .summary-hint {
      flex: 1 1 auto;
      min-width: 0;
      overflow: hidden;
      color: var(--muted);
      font-size: 12px;
      font-weight: 450;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .advanced summary::after {
      content: "";
      flex: 0 0 auto;
      width: 7px;
      height: 7px;
      margin: 0 4px 4px 2px;
      border-right: 1.5px solid var(--muted);
      border-bottom: 1.5px solid var(--muted);
      transform: rotate(45deg);
      transition: transform .2s ease, margin .2s ease;
    }
    .advanced[open] summary::after {
      margin-bottom: -2px;
      transform: rotate(-135deg);
    }
    .advanced .panel-grid { padding-bottom: 16px; }
    @media (prefers-color-scheme: dark) {
      :root {
        color-scheme: dark;
        --bg: #0b0b0d;
        --panel: rgba(24, 24, 27, .82);
        --panel-strong: rgba(24, 24, 27, .96);
        --text: #f4f4f5;
        --muted: #a1a1aa;
        --line: rgba(39, 39, 42, .95);
        --line-strong: #52525b;
        --primary: #f4f4f5;
        --primary-soft: #1b1b1f;
        --danger-bg: #450a0a;
        --danger: #fca5a5;
      }
      body {
        background:
          radial-gradient(circle at 100% 0%, rgba(96, 165, 250, .08), transparent 32rem),
          radial-gradient(circle at 0% 100%, rgba(255, 255, 255, .03), transparent 28rem),
          var(--bg);
      }
      main { border-color: var(--line); background: rgba(15, 15, 18, .66); box-shadow: 0 22px 70px -34px rgba(0, 0, 0, .8); }
      .brand-mark { background: #f4f4f5; color: #18181b; box-shadow: 0 16px 34px -14px rgba(0, 0, 0, .65); }
      .panel-title { color: var(--text); }
      .summary-title { color: var(--text); }
      label { color: #d4d4d8; }
      input, select { background: #18181b; border-color: var(--line); }
      input:focus, select:focus { background: #1b1b1f; border-color: #71717a; box-shadow: 0 0 0 3px rgba(96, 165, 250, .18); }
      .panel, .check, .badge, .advanced { background: rgba(24, 24, 27, .68); }
      .check:hover { background: #1b1b1f; border-color: var(--line-strong); box-shadow: none; }
      .badge, .advanced summary { color: var(--muted); }
      button { background: var(--primary); color: #18181b; box-shadow: 0 16px 34px -14px rgba(0, 0, 0, .65); }
      button:hover { background: #ffffff; box-shadow: 0 16px 34px -14px rgba(0, 0, 0, .8); }
      button:focus-visible, summary:focus-visible, .check:focus-within { outline-color: #60a5fa; }
      .alert { border: 1px solid #7f1d1d; }
    }
    @media (prefers-reduced-motion: reduce) {
      *, *::before, *::after { animation-duration: .01ms !important; transition-duration: .01ms !important; }
    }
    @media (max-width: 760px) {
      .summary-hint { display: none; }
    }
    @media (max-width: 640px) {
      body { padding: 10px; }
      main { padding: 10px; border-radius: 18px; }
      form { padding: 10px; }
      .basic-panel { padding: 12px; }
      .setup-header { align-items: flex-start; padding: 6px 4px 12px; }
      .title-wrap { align-items: flex-start; }
      .form-grid, .panel-grid, .panel-wide { grid-template-columns: 1fr; }
      .panel-wide { gap: 12px; }
      .grid, .checks { grid-template-columns: 1fr; }
      .span-2 { grid-column: auto; }
      .row { grid-template-columns: 1fr; }
      .badge { display: none; }
    }
  </style>
</head>
<body>
  <main>
    <div class="setup-header">
      <div class="title-wrap">
        <div class="brand-mark"><img src="/console/favicon.png" alt=""></div>
        <div>
          <h1>初始化 {{.SiteName}}</h1>
          <p>设置管理员账号与密码即可开始；上传限制、取件策略等可稍后在后台调整。</p>
        </div>
      </div>
      <span class="badge">首次配置向导</span>
    </div>
    <form method="post" action="/setup" autocomplete="off">
      {{.ErrorBlock}}
      <section class="panel basic-panel">
        <div class="panel-heading">
          <div>
            <h2>管理员账号</h2>
            <p>这些信息用于首次登录控制台，请妥善保管。</p>
          </div>
          <span class="tag">必需</span>
        </div>
        <div class="form-grid">
          <div class="field">
            <label for="site_name">站点名称</label>
            <input id="site_name" name="site_name" maxlength="80" value="{{.SiteName}}" placeholder="清羽分享">
          </div>
          <div class="field">
            <label for="admin_username">管理员账号</label>
            <input id="admin_username" name="admin_username" maxlength="32" value="{{.AdminUsername}}" placeholder="admin" required autocomplete="username">
            <p class="help">登录控制台时使用，可稍后在「系统与 IP 库」中修改</p>
          </div>
          <div class="field">
            <label for="admin_password">管理员密码</label>
            <input id="admin_password" name="admin_password" type="password" minlength="8" pattern="\S+" title="不能包含空格或其他空白字符" required autofocus autocomplete="new-password">
            <p class="help">不能包含空格或其他空白字符</p>
          </div>
          <div class="field">
            <label for="confirm_password">确认管理员密码</label>
            <input id="confirm_password" name="confirm_password" type="password" minlength="8" pattern="\S+" title="不能包含空格或其他空白字符" required autocomplete="new-password">
          </div>
        </div>
      </section>

      <details class="advanced">
        <summary><span class="summary-title">高级设置</span><span class="summary-hint">上传限制、取件策略与保存时间，可稍后在后台修改</span></summary>
        <div class="panel-grid">
        <section class="panel">
          <div class="panel-title">上传设置</div>
          <label for="upload_size_value">单文件大小限制</label>
          <div class="row">
            <input id="upload_size_value" name="upload_size_value" type="number" min="1" value="{{.UploadSizeValue}}" required>
            <select name="upload_size_unit" aria-label="文件大小单位">
              {{.SizeUnitOptions}}
            </select>
          </div>

          <label for="upload_count">上传频率 <span class="compact-help">次数 / 分钟</span></label>
          <div class="row">
            <input id="upload_count" name="upload_count" type="number" min="1" value="{{.UploadCount}}" required>
            <input name="upload_minute" type="number" min="1" value="{{.UploadMinute}}" aria-label="上传检测窗口分钟" required>
          </div>

          <div class="grid">
            <input type="hidden" name="open_upload" value="0">
            <label class="check"><input type="checkbox" name="open_upload" value="1"{{.OpenUploadChecked}}> 允许游客上传</label>
            <input type="hidden" name="enable_chunk" value="0">
            <label class="check"><input type="checkbox" name="enable_chunk" value="1"{{.ChunkChecked}}> 启用切片上传</label>
          </div>
        </section>

        <section class="panel">
          <div class="panel-title">取件与保存</div>
          <label for="error_count">取件错误频率 <span class="compact-help">次数 / 分钟</span></label>
          <div class="row">
            <input id="error_count" name="error_count" type="number" min="1" value="{{.ErrorCount}}" required>
            <input name="error_minute" type="number" min="1" value="{{.ErrorMinute}}" aria-label="取件错误检测窗口分钟" required>
          </div>

          <label for="login_count">管理员登录失败频率 <span class="compact-help">次数 / 分钟</span></label>
          <div class="row">
            <input id="login_count" name="login_count" type="number" min="1" value="{{.LoginCount}}" required>
            <input name="login_minute" type="number" min="1" value="{{.LoginMinute}}" aria-label="登录失败检测窗口分钟" required>
          </div>

          <label for="save_time_value">最长保存时间</label>
          <div class="row">
            <input id="save_time_value" name="save_time_value" type="number" min="1" value="{{.SaveTimeValue}}" required>
            <select name="save_time_unit" aria-label="最长保存时间单位">
              {{.SaveTimeUnitOptions}}
            </select>
          </div>

          <label for="code_generate_type">提取码类型</label>
          <select id="code_generate_type" name="code_generate_type">
            {{.CodeTypeOptions}}
          </select>
        </section>

        <section class="panel panel-wide">
          <div>
            <div class="panel-title">可用策略</div>
          <label>允许的过期方式</label>
          <div class="checks">
            {{.ExpireStyleInputs}}
          </div>
          </div>

          <div>
          <label for="allowed_file_types">允许文件类型 <span class="compact-help">逗号分隔，* 表示不限制</span></label>
          <input id="allowed_file_types" name="allowed_file_types" value="{{.AllowedTypes}}" placeholder="* 或 .zip, image/*">
          </div>
        </section>
        </div>
      </details>
      <button type="submit">完成初始化</button>
    </form>
  </main>
</body>
</html>`

const setupSuccessPage = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta http-equiv="refresh" content="5;url=/console/#/login">
  <title>初始化完成</title>
  <style>
    :root { color-scheme: light dark; --bg: #f5f5f7; --panel: #ffffff; --text: #18181b; --muted: #71717a; --line: #e4e4e7; --accent: #18181b; --accent-text: #ffffff; --ok-bg: #ecfdf5; --ok: #047857; }
    @media (prefers-color-scheme: dark) {
      :root { --bg: #0b0b0d; --panel: #151518; --text: #f4f4f5; --muted: #a1a1aa; --line: #27272a; --accent: #f4f4f5; --accent-text: #18181b; --ok-bg: #052e16; --ok: #6ee7b7; }
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      min-height: 100vh;
      display: grid;
      place-items: center;
      padding: 24px;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "Microsoft YaHei", sans-serif;
      background:
        radial-gradient(circle at 100% 0%, rgba(37, 99, 235, .08), transparent 32rem),
        var(--bg);
      color: var(--text);
    }
    main {
      width: min(100%, 440px);
      padding: 32px 28px;
      border: 1px solid var(--line);
      border-radius: 20px;
      background: var(--panel);
      text-align: center;
      box-shadow: 0 24px 70px -38px rgba(24, 24, 27, .4);
    }
    .mark {
      display: grid;
      place-items: center;
      width: 56px;
      height: 56px;
      margin: 0 auto 16px;
      border-radius: 16px;
      background: var(--ok-bg);
      color: var(--ok);
    }
    .mark svg { width: 28px; height: 28px; }
    h1 { margin: 0 0 8px; font-size: 24px; letter-spacing: -0.02em; }
    p { margin: 0 0 18px; color: var(--muted); line-height: 1.65; font-size: 13.5px; }
    .account {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
      margin: 0 0 20px;
      padding: 11px 14px;
      border: 1px solid var(--line);
      border-radius: 12px;
      background: var(--bg);
      text-align: left;
      font-size: 13px;
    }
    .account span { color: var(--muted); }
    .account strong { font-weight: 700; word-break: break-all; }
    a {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      min-height: 42px;
      padding: 0 20px;
      border-radius: 10px;
      background: var(--accent);
      color: var(--accent-text);
      text-decoration: none;
      font-weight: 700;
      font-size: 13.5px;
    }
    a:hover { opacity: .9; }
    a:focus-visible { outline: 2px solid #2563eb; outline-offset: 2px; }
  </style>
</head>
<body>
  <main>
    <div class="mark" aria-hidden="true">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m20 6-11 11-5-5"/></svg>
    </div>
    <h1>初始化完成</h1>
    <p>管理员密码已设置，页面会自动跳转到登录页；也可以点击下方按钮立即登录。</p>
    <div class="account"><span>管理员账号</span><strong>__ADMIN_USERNAME__</strong></div>
    <a href="/console/#/login">前往登录控制台</a>
  </main>
</body>
</html>`
