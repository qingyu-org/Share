'use strict';

/* 清羽分享 · 人机验证弹层（Cap 自托管 / 极验 v4）
 * 由控制台与公共主题共用；仅在服务端返回 CAPTCHA_REQUIRED 时按需加载。 */
(function () {
  if (window.QingyuCaptcha) return;

  const STYLE_ID = 'qy-captcha-style';
  let active = null;
  let configPromise = null;

  function injectStyle() {
    if (document.getElementById(STYLE_ID)) return;
    const style = document.createElement('style');
    style.id = STYLE_ID;
    style.textContent = `
      .qy-captcha-backdrop {
        position: fixed; inset: 0; z-index: 10000; display: flex; align-items: center; justify-content: center;
        padding: 20px; background: rgba(24, 27, 24, .42); backdrop-filter: blur(3px);
        font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans CJK SC", system-ui, sans-serif;
      }
      .qy-captcha-card {
        position: relative; width: min(430px, 100%); box-sizing: border-box; padding: 22px 22px 16px;
        color: #2b3630; background: #fffdf6; border: 1.5px solid #c9bda4;
        border-radius: 16px 9px 17px 10px / 10px 17px 9px 16px;
        box-shadow: 6px 7px 0 rgba(73, 57, 35, .14), 0 24px 60px -28px rgba(30, 35, 30, .45);
      }
      .qy-captcha-card::before {
        content: ""; position: absolute; top: -10px; left: 50%; width: 74px; height: 20px;
        transform: translateX(-50%) rotate(-1.5deg); background: rgba(238, 205, 128, .62);
        border-left: 1px dashed rgba(150, 120, 60, .25); border-right: 1px dashed rgba(150, 120, 60, .25);
      }
      .qy-captcha-head { display: flex; align-items: flex-start; gap: 12px; }
      .qy-captcha-icon {
        flex: 0 0 auto; display: grid; place-items: center; width: 40px; height: 40px;
        color: #416c53; background: #e4efe1; border: 1.5px solid #b9cdb8;
        border-radius: 12px 7px 13px 8px / 8px 13px 7px 12px;
      }
      .qy-captcha-icon svg { width: 20px; height: 20px; }
      .qy-captcha-head h3 { margin: 1px 0 4px; font-size: 17px; line-height: 1.3; letter-spacing: .01em; }
      .qy-captcha-head p { margin: 0; color: #6f766c; font-size: 12.5px; line-height: 1.6; }
      .qy-captcha-close {
        margin-left: auto; flex: 0 0 auto; width: 30px; height: 30px; border: 1px dashed transparent;
        border-radius: 9px; background: transparent; color: #6f766c; font-size: 20px; line-height: 1;
        cursor: pointer;
      }
      .qy-captcha-close:hover { color: #2b3630; border-color: #c9bda4; background: #f8f2e4; }
      .qy-captcha-body {
        margin-top: 16px; padding: 16px; min-height: 72px; display: flex; flex-direction: column;
        align-items: center; justify-content: center; gap: 10px;
        background: #f8f2e4; border: 1.5px dashed #c9bda4;
        border-radius: 13px 8px 14px 9px / 9px 14px 8px 13px;
      }
      .qy-captcha-slot { width: 100%; display: flex; flex-direction: column; align-items: center; gap: 8px; }
      .qy-captcha-slot cap-widget {
        display: block; width: 100%; max-width: 300px; margin: 0 auto;
        --cap-widget-width: 100%;
      }
      .qy-captcha-slot > div { width: 100%; max-width: 300px; }
      .qy-captcha-status { margin: 0; min-height: 18px; color: #6f766c; font-size: 12px; text-align: center; line-height: 1.5; }
      .qy-captcha-status.is-error { color: #b45309; }
      .qy-captcha-foot { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-top: 14px; }
      .qy-captcha-foot span { color: #8a8f86; font-size: 11.5px; }
      .qy-captcha-cancel {
        padding: 7px 14px; border: 1.5px solid #c9bda4; border-radius: 9px 5px 10px 6px / 6px 10px 5px 9px;
        background: #fffdf6; color: #2b3630; font-size: 12.5px; font-weight: 600; cursor: pointer;
      }
      .qy-captcha-cancel:hover { background: #f8f2e4; }
      .qy-captcha-backdrop.qy-captcha-dark { background: rgba(0, 0, 0, .62); }
      .qy-captcha-dark .qy-captcha-card {
        color: #f1f0ed; background: #18191a; border-color: #45464a;
        box-shadow: 6px 7px 0 rgba(0, 0, 0, .35), 0 24px 60px -28px rgba(0, 0, 0, .8);
      }
      .qy-captcha-dark .qy-captcha-card::before { background: rgba(255, 255, 255, .12); border-color: rgba(255, 255, 255, .08); }
      .qy-captcha-dark .qy-captcha-icon { color: #f1f0ed; background: #2a2b2d; border-color: #45464a; }
      .qy-captcha-dark .qy-captcha-head p, .qy-captcha-dark .qy-captcha-status,
      .qy-captcha-dark .qy-captcha-foot span, .qy-captcha-dark .qy-captcha-close { color: #a4a3a0; }
      .qy-captcha-dark .qy-captcha-body { background: #202123; border-color: #45464a; }
      .qy-captcha-dark .qy-captcha-close:hover { color: #f1f0ed; background: #202123; border-color: #45464a; }
      .qy-captcha-dark .qy-captcha-cancel { color: #f1f0ed; background: #18191a; border-color: #45464a; }
      .qy-captcha-dark .qy-captcha-cancel:hover { background: #202123; }
      .qy-captcha-dark .qy-captcha-status.is-error { color: #f0b35a; }
    `;
    document.head.appendChild(style);
  }

  function isDarkPage() {
    if (document.documentElement.classList.contains('light')) return false;
    if (document.documentElement.classList.contains('dark')) return true;
    if (document.body.classList.contains('dark')) return true;
    if (document.querySelector('.app-container.dark')) return true;
    if (document.querySelector('.app-container.light')) return false;
    try { return window.matchMedia('(prefers-color-scheme: dark)').matches; } catch (error) { return false; }
  }

  function loadScript(src) {
    return new Promise((resolve, reject) => {
      if (!src) { reject(new Error('验证脚本地址为空')); return; }
      const existing = [...document.scripts].find((s) => s.src === src);
      if (existing && existing.dataset.qyLoaded === '1') { resolve(); return; }
      const script = document.createElement('script');
      script.src = src;
      script.async = true;
      script.dataset.qyCaptchaScript = '1';
      script.onload = () => { script.dataset.qyLoaded = '1'; resolve(); };
      script.onerror = () => reject(new Error('验证组件加载失败，请检查网络或验证服务地址'));
      document.head.appendChild(script);
    });
  }

  function fetchConfig() {
    if (!configPromise) {
      configPromise = fetch('/captcha/config', { credentials: 'same-origin', headers: { Accept: 'application/json' } })
        .then((res) => res.json())
        .then((payload) => (payload && payload.detail) || {})
        .catch((error) => { configPromise = null; throw error; });
    }
    return configPromise;
  }

  async function precheck(scope) {
    if (!scope) return { required: false };
    try {
      const res = await fetch('/captcha/precheck?scope=' + encodeURIComponent(scope), {
        credentials: 'same-origin',
        headers: { Accept: 'application/json' },
      });
      if (!res.ok) return { required: false };
      const payload = await res.json();
      const detail = payload && payload.detail;
      if (!detail || !detail.required) return { required: false };
      return { required: true, provider: detail.provider || '', scope: detail.scope || scope };
    } catch (error) {
      return { required: false };
    }
  }

  // Ask the server whether this scope needs a captcha before sending a heavy
  // request (e.g. an upload), so the browser verifies first and uploads once.
  async function ensure(scope) {
    const check = await precheck(scope);
    if (!check.required) return true;
    try {
      return await verify({ code: 'CAPTCHA_REQUIRED', scope: check.scope, provider: check.provider });
    } catch (error) {
      return false;
    }
  }

  function verify(detail) {
    if (active) return active.promise;
    const scope = (detail && detail.scope) || '';
    const expectedProvider = (detail && detail.provider) || '';
    let resolveOuter;
    let rejectOuter;
    const promise = new Promise((resolve, reject) => { resolveOuter = resolve; rejectOuter = reject; });
    let settled = false;
    let backdrop = null;
    let statusEl = null;
    let slotEl = null;
    let capWidget = null;
    let geetestObj = null;
    let previousFocus = document.activeElement;

    function setStatus(text, isError) {
      if (!statusEl) return;
      statusEl.textContent = text || '';
      statusEl.classList.toggle('is-error', !!isError);
    }

    function cleanup() {
      document.removeEventListener('keydown', onKey, true);
      if (backdrop && backdrop.parentNode) backdrop.parentNode.removeChild(backdrop);
      active = null;
      if (previousFocus && typeof previousFocus.focus === 'function') {
        try { previousFocus.focus(); } catch (error) { /* ignore */ }
      }
    }

    function finish(ok, error) {
      if (settled) return;
      settled = true;
      cleanup();
      if (ok) resolveOuter(true);
      else if (error) rejectOuter(error);
      else resolveOuter(false);
    }

    function onKey(event) {
      if (event.key === 'Escape') {
        event.preventDefault();
        finish(false);
      }
    }

    async function submitToken(token) {
      setStatus('正在确认验证结果…', false);
      try {
        const res = await fetch('/captcha/verify', {
          method: 'POST',
          credentials: 'same-origin',
          headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
          body: JSON.stringify({ provider: expectedProvider || undefined, scope, token }),
        });
        let payload = null;
        try { payload = await res.json(); } catch (error) { payload = null; }
        if (res.ok) {
          setStatus('验证通过，正在继续…', false);
          finish(true);
          return;
        }
        const detailObj = payload && payload.detail;
        const message = (detailObj && (detailObj.message || detailObj.msg)) || (payload && payload.message) || '验证未通过，请重试';
        setStatus(message, true);
        if (capWidget && typeof capWidget.reset === 'function') capWidget.reset();
        if (geetestObj && typeof geetestObj.reset === 'function') geetestObj.reset();
      } catch (error) {
        setStatus('网络连接失败，请稍后重试', true);
      }
    }

    async function mountCap(cfg, capCfg) {
      if (capCfg.wasm_url) window.CAP_CUSTOM_WASM_URL = capCfg.wasm_url;
      if (capCfg.hashwx_url) window.CAP_CUSTOM_HASHWX_URL = capCfg.hashwx_url;
      await loadScript(capCfg.widget_script);
      if (window.customElements && window.customElements.whenDefined) {
        await Promise.race([
          window.customElements.whenDefined('cap-widget'),
          new Promise((_, reject) => setTimeout(() => reject(new Error('验证组件初始化超时')), 15000)),
        ]);
      }
      capWidget = document.createElement('cap-widget');
      capWidget.setAttribute('data-cap-api-endpoint', capCfg.endpoint);
      capWidget.setAttribute('data-cap-action', 'rate_limit');
      capWidget.setAttribute('data-cap-lang', 'zh-cn');
      capWidget.setAttribute('data-cap-theme', isDarkPage() ? 'dark' : 'light');
      capWidget.addEventListener('solve', (event) => {
        const token = event && event.detail && event.detail.token;
        if (token) submitToken(token);
      });
      capWidget.addEventListener('error', (event) => {
        const message = event && event.detail && event.detail.message;
        setStatus(message || '验证失败，请重试', true);
      });
      slotEl.appendChild(capWidget);
      setStatus('点击上方复选框完成验证', false);
    }

    async function mountGeetest(cfg, geetestCfg) {
      await loadScript('https://static.geetest.com/v4/gt4.js');
      if (typeof window.initGeetest4 !== 'function') throw new Error('极验组件加载失败');
      await new Promise((resolve, reject) => {
        let done = false;
        const timer = setTimeout(() => {
          if (!done) { done = true; reject(new Error('极验初始化超时，请稍后重试')); }
        }, 15000);
        try {
          window.initGeetest4({
            captchaId: geetestCfg.captcha_id,
            product: 'popup',
            language: 'zho',
            protocol: location.protocol + '//',
            nativeButton: { width: '100%', height: '44px' },
          }, (captcha) => {
            if (done) return;
            done = true;
            clearTimeout(timer);
            geetestObj = captcha;
            try { captcha.appendTo(slotEl); } catch (error) { /* ignore */ }
            captcha.onReady(() => { setStatus('点击上方按钮完成验证', false); resolve(); });
            captcha.onSuccess(() => {
              const result = captcha.getValidate();
              if (result) submitToken(result);
            });
            captcha.onError(() => { setStatus('验证加载异常，请重试', true); });
            captcha.onClose(() => { setStatus('请完成验证后继续', false); });
          });
        } catch (error) {
          if (!done) { done = true; clearTimeout(timer); reject(error); }
        }
      });
    }

    async function start() {
      injectStyle();
      const dark = isDarkPage();
      backdrop = document.createElement('div');
      backdrop.className = 'qy-captcha-backdrop' + (dark ? ' qy-captcha-dark' : '');
      backdrop.innerHTML = `
        <div class="qy-captcha-card" role="dialog" aria-modal="true" aria-labelledby="qy-captcha-title">
          <div class="qy-captcha-head">
            <span class="qy-captcha-icon" aria-hidden="true">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M12 22s8-3.5 8-10V5l-8-3-8 3v7c0 6.5 8 10 8 10Z"/><path d="m9 12 2 2 4-4"/></svg>
            </span>
            <div>
              <h3 id="qy-captcha-title">安全验证</h3>
              <p>操作有些频繁，完成一次验证即可继续。</p>
            </div>
            <button class="qy-captcha-close" type="button" aria-label="关闭验证">×</button>
          </div>
          <div class="qy-captcha-body">
            <div class="qy-captcha-slot"></div>
            <p class="qy-captcha-status" role="status">正在准备验证…</p>
          </div>
          <div class="qy-captcha-foot">
            <span>验证仅用于本次操作</span>
            <button class="qy-captcha-cancel" type="button">取消</button>
          </div>
        </div>`;
      document.body.appendChild(backdrop);
      slotEl = backdrop.querySelector('.qy-captcha-slot');
      statusEl = backdrop.querySelector('.qy-captcha-status');
      backdrop.querySelector('.qy-captcha-close').addEventListener('click', () => finish(false));
      backdrop.querySelector('.qy-captcha-cancel').addEventListener('click', () => finish(false));
      backdrop.addEventListener('click', (event) => { if (event.target === backdrop) finish(false); });
      document.addEventListener('keydown', onKey, true);
      const closeBtn = backdrop.querySelector('.qy-captcha-close');
      if (closeBtn) closeBtn.focus();

      try {
        const cfg = await fetchConfig();
        if (!cfg || !cfg.enabled) {
          setStatus('站点尚未启用人机验证，请稍后再试', true);
          return;
        }
        const provider = expectedProvider || cfg.provider;
        if (provider !== cfg.provider) {
          setStatus('验证方式已更新，请刷新页面后重试', true);
          return;
        }
        if (provider === 'cap') {
          await mountCap(cfg, cfg.cap || {});
        } else if (provider === 'geetest') {
          await mountGeetest(cfg, cfg.geetest || {});
        } else {
          setStatus('不支持的人机验证方式', true);
        }
      } catch (error) {
        setStatus((error && error.message) || '验证组件加载失败，请稍后重试', true);
      }
    }

    active = { promise, finish };
    start();
    return promise;
  }

  window.QingyuCaptcha = {
    verify,
    ensure,
    close() { if (active && active.finish) active.finish(false); },
    resetConfig() { configPromise = null; },
  };
})();
