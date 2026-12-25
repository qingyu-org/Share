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
      --bg: #f4efe2;
      --panel: rgba(255, 253, 246, .94);
      --panel-strong: #fffdf6;
      --panel-soft: #f8f2e4;
      --text: #2b3630;
      --label: #4b564e;
      --muted: #6f766c;
      --faint: #9a988b;
      --line: #e3d9c5;
      --line-strong: #c9bda4;
      --primary: #557f64;
      --primary-text: #fffdf6;
      --primary-soft: #e4efe1;
      --danger-bg: #fbe5df;
      --danger: #b54f44;
      --tape: rgba(238, 205, 128, .62);
      --highlight: rgba(240, 198, 92, .38);
      --font-body: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans CJK SC", system-ui, sans-serif;
      --font-display: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans CJK SC", system-ui, sans-serif;
      --radius: 14px 7px 15px 8px / 8px 15px 7px 14px;
      --radius-sm: 9px 5px 10px 6px / 6px 10px 5px 9px;
    }
    * { box-sizing: border-box; }
    html, body { background-color: #f4efe2; }
    body {
      margin: 0;
      min-height: 100vh;
      padding: clamp(20px, 5vh, 48px) 16px;
      font-family: var(--font-body);
      background-color: #f4efe2;
      background-image:
        url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='180' height='180' viewBox='0 0 180 180'%3E%3Cfilter id='p'%3E%3CfeTurbulence type='fractalNoise' baseFrequency='.8' numOctaves='2' stitchTiles='stitch'/%3E%3C/filter%3E%3Crect width='180' height='180' filter='url(%23p)' opacity='.055'/%3E%3C/svg%3E"),
        linear-gradient(rgba(83, 63, 36, .045) 1px, transparent 1px),
        linear-gradient(90deg, rgba(83, 63, 36, .032) 1px, transparent 1px);
      background-size: 180px 180px, 26px 26px, 26px 26px;
      color: var(--text);
    }
    button:focus-visible, summary:focus-visible, .check:focus-within, input:focus-visible, select:focus-visible {
      outline: 2px dashed var(--primary);
      outline-offset: 3px;
    }
    main {
      position: relative;
      width: min(100%, 900px);
      margin: 36px auto 0;
      padding: 20px;
      border: 1.5px solid var(--line-strong);
      border-radius: var(--radius);
      background: var(--panel);
      box-shadow: 5px 6px 0 rgba(73, 57, 35, .12), 0 22px 50px -30px rgba(73, 57, 35, .4);
      backdrop-filter: none;
    }
    main::before {
      content: "";
      position: absolute;
      top: -11px;
      left: 50%;
      width: 96px;
      height: 22px;
      transform: translateX(-50%) rotate(-2deg);
      background: var(--tape);
      background-image: repeating-linear-gradient(90deg, rgba(255, 255, 255, .22) 0 2px, transparent 2px 6px);
      border-left: 1px dashed rgba(107, 84, 46, .25);
      border-right: 1px dashed rgba(107, 84, 46, .25);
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
      width: 44px;
      height: 44px;
      display: grid;
      place-items: center;
      overflow: hidden;
      border: 1.5px solid var(--line-strong);
      border-radius: 11px 6px 12px 7px / 7px 12px 6px 11px;
      background: var(--panel-soft);
      color: var(--text);
      font-weight: 800;
      transform: rotate(-2deg);
      box-shadow: 2px 3px 0 rgba(73, 57, 35, .12);
    }
    .brand-mark img { width: 100%; height: 100%; display: block; object-fit: cover; }
    .title-wrap { min-width: 0; display: flex; align-items: center; gap: 12px; }
    h1 {
      margin: 0;
      font-family: var(--font-display);
      font-size: 27px;
      line-height: 1.25;
      font-weight: 700;
      letter-spacing: .02em;
      display: inline-block;
      background: linear-gradient(transparent 64%, var(--highlight) 64%, var(--highlight) 91%, transparent 91%);
      padding: 0 3px;
    }
    p { margin: 4px 0 0; color: var(--muted); line-height: 1.55; font-size: 13px; }
    form {
      margin: 0;
      padding: 16px;
      border: 1.5px solid var(--line-strong);
      border-radius: var(--radius);
      background: var(--panel-strong);
      box-shadow: 2px 3px 0 rgba(73, 57, 35, .08);
    }
    .basic-panel { padding: 16px; border-radius: var(--radius-sm); }
    .panel-heading { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; margin-bottom: 12px; }
    .panel-heading h2 { margin: 0; font-family: var(--font-display); font-size: 18px; line-height: 1.35; font-weight: 700; }
    .panel-heading p { margin-top: 3px; font-size: 12.5px; }
    .tag {
      flex: 0 0 auto;
      margin-top: 1px;
      padding: 3px 9px;
      border: 1px dashed var(--line-strong);
      border-radius: 7px 4px 8px 5px / 5px 8px 4px 7px;
      background: var(--panel-soft);
      color: var(--muted);
      font-size: 11px;
      font-weight: 650;
      line-height: 1.4;
    }
    .form-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 2px 14px; }
    .field { min-width: 0; }
    .panel-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
    .panel {
      min-width: 0;
      padding: 14px;
      border: 1.5px solid var(--line);
      border-radius: var(--radius-sm);
      background: var(--panel-soft);
    }
    .panel-wide { grid-column: 1 / -1; display: grid; grid-template-columns: minmax(0, 1.3fr) minmax(0, .9fr); gap: 16px; align-items: start; }
    .panel-title { margin: 0 0 2px; color: var(--text); font-family: var(--font-display); font-size: 15px; font-weight: 700; }
    label { display: block; margin: 9px 0 5px; font-weight: 650; font-size: 12px; color: var(--label); letter-spacing: .02em; }
    input, select {
      width: 100%;
      height: 38px;
      border: 1.5px solid var(--line-strong);
      border-radius: var(--radius-sm);
      padding: 0 11px;
      font: inherit;
      color: var(--text);
      outline: none;
      background: #fffef9;
      box-shadow: inset 0 1px 0 rgba(73, 57, 35, .04);
      transition: border-color .16s ease, box-shadow .16s ease, background-color .16s ease;
    }
    input:hover, select:hover { border-color: #b7a888; }
    input:focus, select:focus {
      border-color: var(--primary);
      background: #fff;
      box-shadow: 0 0 0 3px rgba(85, 127, 100, .18);
    }
    .grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 12px; }
    .full { grid-column: 1 / -1; }
    .span-2 { grid-column: span 2; }
    .row { display: grid; grid-template-columns: minmax(0, 1fr) 88px; gap: 8px; }
    .checks { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 6px; }
    .check {
      display: flex;
      align-items: center;
      gap: 8px;
      min-height: 38px;
      margin: 0;
      padding: 0 10px;
      border: 1.5px solid var(--line-strong);
      border-radius: var(--radius-sm);
      font-weight: 600;
      font-size: 13px;
      color: var(--text);
      white-space: nowrap;
      background: #fffef9;
      transition: border-color .16s ease, background-color .16s ease;
    }
    .check:hover { border-color: var(--primary); background: var(--primary-soft); }
    .check input { width: 16px; height: 16px; padding: 0; box-shadow: none; }
    .section-title { display: none; }
    .help { margin: 4px 0 0; font-size: 12px; color: var(--muted); }
    .alert {
      margin-bottom: 10px;
      padding: 10px 13px;
      border: 1.5px solid color-mix(in srgb, var(--danger) 35%, var(--line));
      border-radius: var(--radius-sm);
      background: var(--danger-bg);
      color: var(--danger);
      font-size: 13px;
    }
    button {
      width: 100%;
      height: 44px;
      margin-top: 14px;
      border: 1.5px solid var(--primary);
      border-radius: var(--radius-sm);
      background: var(--primary);
      color: var(--primary-text);
      font: inherit;
      font-weight: 700;
      letter-spacing: .04em;
      cursor: pointer;
      box-shadow: 2px 3px 0 rgba(47, 76, 61, .24);
      transition: transform .12s ease, box-shadow .12s ease, background-color .16s ease;
    }
    button:hover { background: #46705a; transform: translate(-1px, -1px); box-shadow: 3px 4px 0 rgba(47, 76, 61, .28); }
    button:active { transform: translate(1px, 1px); box-shadow: 1px 1px 0 rgba(47, 76, 61, .2); }
    .hint { margin-top: 8px; margin-bottom: 0; font-size: 12px; }
    .compact-help { display: inline; margin-left: 6px; color: var(--muted); font-weight: 500; font-size: 12px; }
    .topline { display: none; }
    .badge {
      min-height: 28px;
      display: inline-flex;
      align-items: center;
      padding: 0 10px;
      border: 1px dashed var(--line-strong);
      border-radius: 8px 5px 9px 5px / 5px 9px 5px 8px;
      background: var(--panel-soft);
      color: var(--muted);
      font-size: 12px;
      font-weight: 650;
      white-space: nowrap;
    }
    .advanced {
      margin-top: 14px;
      padding: 0 16px;
      border: 1.5px dashed var(--line-strong);
      border-radius: var(--radius-sm);
      background: var(--panel-soft);
    }
    .advanced summary { display: flex; align-items: center; gap: 10px; padding: 14px 2px; font-size: 13px; cursor: pointer; list-style: none; }
    .advanced summary::-webkit-details-marker { display: none; }
    .summary-title { flex: 0 0 auto; color: var(--text); font-family: var(--font-display); font-size: 14px; font-weight: 700; }
    .summary-hint { flex: 1 1 auto; min-width: 0; overflow: hidden; color: var(--muted); font-size: 12px; font-weight: 450; text-overflow: ellipsis; white-space: nowrap; }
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
    .advanced[open] summary::after { margin-bottom: -2px; transform: rotate(-135deg); }
    .advanced .panel-grid { padding-bottom: 16px; }
    @media (prefers-color-scheme: dark) {
      :root {
        color-scheme: dark;
        --bg: #0f1011;
        --panel: rgba(24, 25, 26, .95);
        --panel-strong: #18191a;
        --panel-soft: #202123;
        --text: #f1f0ed;
        --label: #d6d5d1;
        --muted: #a4a3a0;
        --faint: #777774;
        --line: #2b2c2e;
        --line-strong: #45464a;
        --primary: #e2e1dd;
        --primary-text: #161718;
        --primary-soft: #2a2b2d;
        --danger-bg: #3d2725;
        --danger: #e2a198;
        --tape: rgba(255, 255, 255, .12);
        --highlight: rgba(255, 255, 255, .13);
      }
      html, body { background-color: #0f1011; }
      body {
        background-color: #0f1011;
        background-image:
          url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='180' height='180' viewBox='0 0 180 180'%3E%3Cfilter id='p'%3E%3CfeTurbulence type='fractalNoise' baseFrequency='.8' numOctaves='2' stitchTiles='stitch'/%3E%3C/filter%3E%3Crect width='180' height='180' filter='url(%23p)' opacity='.05'/%3E%3C/svg%3E"),
          linear-gradient(rgba(255, 255, 255, .035) 1px, transparent 1px),
          linear-gradient(90deg, rgba(255, 255, 255, .025) 1px, transparent 1px);
        background-size: 180px 180px, 26px 26px, 26px 26px;
      }
      main { background: var(--panel); box-shadow: 5px 6px 0 rgba(0, 0, 0, .28), 0 22px 50px -30px rgba(0, 0, 0, .7); }
      .panel, .advanced { background: var(--panel-soft); }
      input, select, .check { background: #1f2022; color: var(--text); }
      input:focus, select:focus { background: #232426; }
      .check:hover { background: var(--primary-soft); }
      button:hover { background: #f4f4f1; }
      .brand-mark { background: var(--panel-soft); color: var(--text); }
    }
    @media (prefers-reduced-motion: reduce) {
      *, *::before, *::after { animation-duration: .01ms !important; transition-duration: .01ms !important; }
    }
    @media (max-width: 760px) { .summary-hint { display: none; } }
    @media (max-width: 640px) {
      body { padding: 10px; }
      main { margin-top: 28px; padding: 12px; }
      form { padding: 10px; }
      .basic-panel { padding: 12px; }
      .setup-header { align-items: flex-start; padding: 6px 4px 12px; }
      .title-wrap { align-items: flex-start; }
      h1 { font-size: 23px; }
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
    :root {
      color-scheme: light;
      --bg: #f4efe2;
      --panel: #fffdf6;
      --panel-soft: #f8f2e4;
      --text: #2b3630;
      --muted: #6f766c;
      --line: #e3d9c5;
      --line-strong: #c9bda4;
      --accent: #557f64;
      --accent-text: #fffdf6;
      --ok-bg: #e4efe1;
      --ok: #3f7a58;
      --tape: rgba(238, 205, 128, .62);
      --highlight: rgba(240, 198, 92, .38);
      --font-body: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans CJK SC", system-ui, sans-serif;
      --font-display: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans CJK SC", system-ui, sans-serif;
    }
    @media (prefers-color-scheme: dark) {
      :root {
        color-scheme: dark;
        --bg: #0f1011;
        --panel: #18191a;
        --panel-soft: #202123;
        --text: #f1f0ed;
        --muted: #a4a3a0;
        --line: #2b2c2e;
        --line-strong: #45464a;
        --accent: #e2e1dd;
        --accent-text: #161718;
        --ok-bg: #2a2b2d;
        --ok: #d6d5d1;
        --tape: rgba(255, 255, 255, .12);
        --highlight: rgba(255, 255, 255, .13);
      }
    }
    * { box-sizing: border-box; }
    html, body { background-color: var(--bg); }
    body {
      margin: 0;
      min-height: 100vh;
      display: grid;
      place-items: center;
      padding: 36px 20px;
      font-family: var(--font-body);
      background-color: var(--bg);
      background-image:
        url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='180' height='180' viewBox='0 0 180 180'%3E%3Cfilter id='p'%3E%3CfeTurbulence type='fractalNoise' baseFrequency='.8' numOctaves='2' stitchTiles='stitch'/%3E%3C/filter%3E%3Crect width='180' height='180' filter='url(%23p)' opacity='.055'/%3E%3C/svg%3E"),
        linear-gradient(rgba(83, 63, 36, .045) 1px, transparent 1px),
        linear-gradient(90deg, rgba(83, 63, 36, .032) 1px, transparent 1px);
      background-size: 180px 180px, 26px 26px, 26px 26px;
      color: var(--text);
    }
    main {
      position: relative;
      width: min(100%, 452px);
      padding: 36px 30px 30px;
      border: 1.5px solid var(--line-strong);
      border-radius: 14px 7px 15px 8px / 8px 15px 7px 14px;
      background: var(--panel);
      text-align: center;
      box-shadow: 5px 6px 0 rgba(73, 57, 35, .12), 0 24px 50px -30px rgba(73, 57, 35, .4);
    }
    main::before {
      content: "";
      position: absolute;
      top: -11px;
      left: 50%;
      width: 90px;
      height: 22px;
      transform: translateX(-50%) rotate(2deg);
      background: var(--tape);
      background-image: repeating-linear-gradient(90deg, rgba(255, 255, 255, .22) 0 2px, transparent 2px 6px);
      border-left: 1px dashed rgba(107, 84, 46, .25);
      border-right: 1px dashed rgba(107, 84, 46, .25);
    }
    .mark {
      display: grid;
      place-items: center;
      width: 58px;
      height: 58px;
      margin: 0 auto 16px;
      border: 1.5px solid var(--line-strong);
      border-radius: 12px 6px 13px 7px / 7px 13px 6px 12px;
      background: var(--ok-bg);
      color: var(--ok);
      transform: rotate(-2deg);
      box-shadow: 2px 3px 0 rgba(73, 57, 35, .12);
    }
    .mark svg { width: 28px; height: 28px; }
    h1 {
      margin: 0 0 8px;
      font-family: var(--font-display);
      font-size: 27px;
      letter-spacing: .02em;
      display: inline-block;
      background: linear-gradient(transparent 64%, var(--highlight) 64%, var(--highlight) 91%, transparent 91%);
      padding: 0 3px;
    }
    p { margin: 0 0 20px; color: var(--muted); line-height: 1.7; font-size: 13.5px; }
    .account {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
      margin: 0 0 20px;
      padding: 11px 14px;
      border: 1.5px dashed var(--line-strong);
      border-radius: 9px 5px 10px 6px / 6px 10px 5px 9px;
      background: var(--panel-soft);
      text-align: left;
      font-size: 13px;
    }
    .account span { color: var(--muted); }
    .account strong { font-weight: 700; word-break: break-all; }
    a {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      min-height: 44px;
      padding: 0 22px;
      border: 1.5px solid var(--accent);
      border-radius: 9px 5px 10px 6px / 6px 10px 5px 9px;
      background: var(--accent);
      color: var(--accent-text);
      text-decoration: none;
      font-weight: 700;
      font-size: 13.5px;
      letter-spacing: .03em;
      box-shadow: 2px 3px 0 rgba(47, 76, 61, .22);
    }
    a:hover { opacity: .92; }
    a:focus-visible { outline: 2px dashed var(--accent); outline-offset: 3px; }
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
