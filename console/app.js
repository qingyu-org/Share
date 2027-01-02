'use strict';

/* =========================================================================
 * 清羽分享（QingyuShare）控制台
 * 单页、无构建依赖；管理端与用户端共用一套外壳，仅按角色显示导航。
 * ========================================================================= */

// 旧版本把 JWT 存在 localStorage；现在会话是 HttpOnly Cookie，脚本读不到。
// 清掉遗留的 token，避免旧凭证长期留在磁盘上。
const LEGACY_TOKEN_KEY = 'fcb_console_token';
try { localStorage.removeItem(LEGACY_TOKEN_KEY); } catch (error) { /* 忽略 */ }

const app = document.getElementById('app');
const toastHost = document.getElementById('toast-host');
const modalRoot = document.getElementById('modal-root');
const truncateTooltip = document.createElement('div');
truncateTooltip.className = 'truncate-tooltip';
truncateTooltip.setAttribute('role', 'tooltip');
truncateTooltip.hidden = true;
document.body.appendChild(truncateTooltip);

/* 控制台与公共主题共用 colorMode 偏好，避免从主题页进入控制台时主题跳变。 */
const THEME_MODE_KEY = 'colorMode';
function applyConsoleTheme() {
  let mode = 'system';
  try { mode = localStorage.getItem(THEME_MODE_KEY) || 'system'; } catch (error) { /* ignore */ }
  let systemDark = false;
  try { systemDark = !!(window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches); } catch (error) { /* ignore */ }
  const dark = mode === 'dark' || (mode !== 'light' && systemDark);
  document.documentElement.classList.toggle('dark', dark);
  document.documentElement.classList.toggle('light', !dark);
}
applyConsoleTheme();
try {
  const media = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)');
  if (media && typeof media.addEventListener === 'function') {
    media.addEventListener('change', () => {
      let mode = 'system';
      try { mode = localStorage.getItem(THEME_MODE_KEY) || 'system'; } catch (error) { /* ignore */ }
      if (mode === 'system') applyConsoleTheme();
    });
  }
} catch (error) { /* ignore */ }
window.addEventListener('storage', (event) => {
  if (!event.key || event.key === THEME_MODE_KEY) applyConsoleTheme();
});
function toggleConsoleTheme() {
  const dark = document.documentElement.classList.contains('dark');
  const next = dark ? 'light' : 'dark';
  try { localStorage.setItem(THEME_MODE_KEY, next); } catch (error) { /* ignore */ }
  applyConsoleTheme();
  const button = document.querySelector('[data-action="toggle-theme"]');
  if (button) button.innerHTML = icon(next === 'dark' ? 'sun' : 'moon');
}

const state = {
  config: null,
  configError: null,
  me: null,
  mode: 'user',
  modeRoutes: { admin: 'admin/overview', user: 'user/overview' },
  cache: { users: {}, providers: {} },
  lists: {},
  uploadTab: 'file',
  shareConfig: null,
  uploadTask: null,
  nextRoute: '',
  externalNext: '',
  loginNotice: '',
  loginNoticeInfo: false,
  lastScrollKey: '',
  shellBrandSignature: '',
  authChecked: false,
  updateInfo: null,
  updateFetchedAt: 0,
  updatePromise: null,
  updateChecking: false,
  updateDismissedVersion: '',
  systemVersion: '',
};

const ICONS = {
  home: '<path d="M3 10.5 12 3l9 7.5"/><path d="M5 9.5V21h14V9.5"/><path d="M9.5 21v-6h5v6"/>',
  users: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>',
  folder: '<path d="M3 7a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z"/>',
  list: '<path d="M8 6h13M8 12h13M8 18h13"/><path d="M3 6h.01M3 12h.01M3 18h.01"/>',
  shield: '<path d="M12 22s8-3.5 8-10V5l-8-3-8 3v7c0 6.5 8 10 8 10Z"/><path d="m9 12 2 2 4-4"/>',
  globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a15 15 0 0 1 0 18 15 15 0 0 1 0-18Z"/>',
  server: '<rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 7.5h.01M7 16.5h.01"/>',
  user: '<circle cx="12" cy="8" r="4"/><path d="M4 21a8 8 0 0 1 16 0"/>',
  logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="m16 17 5-5-5-5M21 12H9"/>',
  menu: '<path d="M4 6h16M4 12h16M4 18h16"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.2-3.2"/>',
  refresh: '<path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/>',
  download: '<path d="M12 3v12"/><path d="m7 10 5 5 5-5"/><path d="M4 21h16"/>',
  upload: '<path d="M12 21V9"/><path d="m7 14 5-5 5 5"/><path d="M4 3h16"/>',
  trash: '<path d="M3 6h18M8 6V4h8v2M6 6l1 15h10l1-15"/><path d="M10 11v6M14 11v6"/>',
  edit: '<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/>',
  key: '<circle cx="7.5" cy="15.5" r="4.5"/><path d="m10.5 12.5 9-9M15 5l3 3M18 2l3 3"/>',
  link: '<path d="M10 13a5 5 0 0 0 7 0l3-3a5 5 0 0 0-7-7l-1 1"/><path d="M14 11a5 5 0 0 0-7 0l-3 3a5 5 0 0 0 7 7l1-1"/>',
  copy: '<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/>',
  x: '<path d="M18 6 6 18M6 6l12 12"/>',
  check: '<path d="m20 6-11 11-5-5"/>',
  mail: '<rect x="2" y="4" width="20" height="16" rx="2"/><path d="m2 7 10 6 10-6"/>',
  arrowLeft: '<path d="m15 18-6-6 6-6"/>',
  arrowRight: '<path d="m9 18 6-6-6-6"/>',
  external: '<path d="M14 3h7v7"/><path d="m10 14 11-11"/><path d="M21 14v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  gauge: '<path d="M3 17a9 9 0 1 1 18 0"/><path d="m12 17 4-5"/><circle cx="12" cy="17" r="1"/>',
  wifi: '<path d="M5 12.5a10 10 0 0 1 14 0"/><path d="M8.5 16a5 5 0 0 1 7 0"/><path d="M2 9a15 15 0 0 1 20 0"/><circle cx="12" cy="19.5" r="1"/>',
  dot: '<circle cx="12" cy="12" r="3"/>',
  drive: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M7 15h.01M11 15h6"/><path d="M7 9h10"/>',
  file: '<path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9Z"/><path d="M14 3v6h6"/>',
  arrowUp: '<path d="m18 15-6-6-6 6"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"/>',
  moon: '<path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79Z"/>',
  code: '<path d="m8 6-6 6 6 6"/><path d="m16 6 6 6-6 6"/>',
};

function icon(name, size) {
  const body = ICONS[name] || ICONS.dot;
  const cls = size ? ` style="width:${size}px;height:${size}px"` : '';
  return `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"${cls} aria-hidden="true">${body}</svg>`;
}

function e(value) {
  return String(value == null ? '' : value)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function ellipsisText(value, className = '', maxWidth = '') {
  const text = String(value == null ? '' : value);
  const style = maxWidth ? ` style="max-width:${maxWidth}"` : '';
  return `<span class="${className ? `${className} ` : ''}cell-ellipsis" data-tooltip-full="${e(text)}"${style}>${e(text)}</span>`;
}

function stackCell(main, sub = '', subClass = 'cell-sub', opts = {}) {
  const mainText = String(main == null ? '' : main);
  const subText = String(sub == null ? '' : sub);
  const cls = opts.compact ? ' cell-truncate-compact' : '';
  return `<div class="cell-truncate${cls}">${ellipsisText(mainText, 'cell-main')}${subText ? ellipsisText(subText, subClass) : ''}</div>`;
}

function fileCell(main, sub = '', opts = {}) {
  return stackCell(main, sub, 'cell-sub mono', opts);
}

function hideTruncateTooltip() {
  truncateTooltip.hidden = true;
  truncateTooltip.textContent = '';
}

function showTruncateTooltip(target) {
  if (!target || target.scrollWidth <= target.clientWidth + 1) {
    hideTruncateTooltip();
    return;
  }
  const full = target.getAttribute('data-tooltip-full');
  if (!full) {
    hideTruncateTooltip();
    return;
  }
  truncateTooltip.textContent = full;
  truncateTooltip.hidden = false;
  const rect = target.getBoundingClientRect();
  const tipRect = truncateTooltip.getBoundingClientRect();
  const margin = 8;
  let left = rect.left;
  if (left + tipRect.width > window.innerWidth - margin) left = window.innerWidth - tipRect.width - margin;
  if (left < margin) left = margin;
  let top = rect.bottom + 8;
  if (top + tipRect.height > window.innerHeight - margin) top = rect.top - tipRect.height - 8;
  if (top < margin) top = margin;
  truncateTooltip.style.left = `${Math.round(left)}px`;
  truncateTooltip.style.top = `${Math.round(top)}px`;
}

function bindTruncateTooltips() {
  document.addEventListener('mouseover', (event) => {
    const target = event.target.closest && event.target.closest('[data-tooltip-full]');
    if (target) showTruncateTooltip(target);
    else hideTruncateTooltip();
  });
  document.addEventListener('mouseout', (event) => {
    const target = event.target.closest && event.target.closest('[data-tooltip-full]');
    if (target && !(event.relatedTarget && target.contains(event.relatedTarget))) hideTruncateTooltip();
  });
  document.addEventListener('focusin', (event) => {
    const target = event.target.closest && event.target.closest('[data-tooltip-full]');
    if (target) showTruncateTooltip(target);
  });
  document.addEventListener('focusout', (event) => {
    if (event.target.closest && event.target.closest('[data-tooltip-full]')) hideTruncateTooltip();
  });
  window.addEventListener('scroll', hideTruncateTooltip, true);
  window.addEventListener('resize', hideTruncateTooltip);
}

function fmtBytes(value) {
  const bytes = Number(value || 0);
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let index = 0;
  let size = bytes;
  while (size >= 1024 && index < units.length - 1) {
    size /= 1024;
    index += 1;
  }
  return `${size >= 100 || index === 0 ? Math.round(size) : size.toFixed(1)} ${units[index]}`;
}

function fmtCount(value) {
  return `${Number(value || 0).toLocaleString('zh-CN')} 次`;
}

function fmtDuration(seconds) {
  const total = Math.max(0, Number(seconds || 0));
  if (!total) return '未限制';
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  if (days) return `${days} 天${hours ? ` ${hours} 小时` : ''}`;
  if (hours) return `${hours} 小时${minutes ? ` ${minutes} 分钟` : ''}`;
  return `${Math.max(1, minutes)} 分钟`;
}

function parseDate(value) {
  if (!value) return null;
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? null : date;
}

function pad(value) {
  return String(value).padStart(2, '0');
}

function fmtDate(value) {
  const date = parseDate(value);
  if (!date) return '—';
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

function fmtDateTime(value) {
  const date = parseDate(value);
  if (!date) return '—';
  return `${fmtDate(date)} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function fmtInputDateTime(value) {
  const date = parseDate(value);
  if (!date) return '';
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/* ------------------------------ 网络 ------------------------------ */

class ApiError extends Error {
  constructor(message, status, code, detail) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.detail = detail;
  }
}

async function api(path, options = {}) {
  const { method = 'GET', body, headers = {}, signal, skipAuthRedirect = false } = options;
  const buildInit = () => {
    // 会话 Cookie 由浏览器自动携带（同源 fetch 默认 credentials: same-origin）。
    const init = { method, headers: { ...headers } };
    if (signal) init.signal = signal;
    if (body instanceof FormData) {
      init.body = body;
    } else if (body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    return init;
  };
  let captchaRetried = false;
  while (true) {
    let response;
    try {
      response = await fetch(path, buildInit());
    } catch (error) {
      if (error && error.name === 'AbortError') throw error;
      throw new ApiError('网络连接失败，请检查服务是否正常', 0, 'NETWORK');
    }
    let text = '';
    try {
      text = await response.text();
    } catch (error) {
      if (error && error.name === 'AbortError') throw error;
      throw new ApiError('网络连接失败，请检查服务是否正常', 0, 'NETWORK');
    }
    let payload = null;
    try {
      payload = text ? JSON.parse(text) : null;
    } catch (error) {
      payload = null;
    }
    if (!response.ok) {
      let detail = payload && payload.detail;
      let message = '';
      let code = '';
      if (detail && typeof detail === 'object' && !Array.isArray(detail)) {
        message = detail.message || detail.msg || '';
        code = detail.code || '';
      } else if (Array.isArray(detail)) {
        message = detail.map((item) => item.msg || item.message || '').filter(Boolean).join('；');
      } else if (typeof detail === 'string') {
        message = detail;
      } else if (payload && payload.message) {
        message = payload.message;
      }
      if (!message) message = `请求失败（HTTP ${response.status}）`;
      if (
        response.status === 423 &&
        code === 'CAPTCHA_REQUIRED' &&
        !captchaRetried &&
        window.QingyuCaptcha &&
        typeof window.QingyuCaptcha.verify === 'function'
      ) {
        captchaRetried = true;
        let passed = false;
        try {
          passed = await window.QingyuCaptcha.verify(detail);
        } catch (error) {
          passed = false;
        }
        if (passed) continue;
      }
      if (response.status === 401 && !skipAuthRedirect) {
        clearSession();
        const current = parseHash();
        if (current.path && !AUTH_PAGE_PATHS.includes(current.path)) {
          rememberNextRoute(currentRouteString());
          state.loginNotice = '登录状态已失效，请重新登录';
          state.loginNoticeInfo = false;
          setTimeout(() => {
            if (!AUTH_PAGE_PATHS.includes(parseHash().path)) {
              navigate('login', { replace: true });
            }
          }, 0);
        }
      }
      throw new ApiError(message, response.status, code, detail);
    }
    return payload && Object.prototype.hasOwnProperty.call(payload, 'detail') ? payload.detail : payload;
  }
}

async function ensureUploadCaptcha() {
  const verifier = window.QingyuCaptcha;
  if (!verifier || typeof verifier.ensure !== 'function') return true;
  try {
    return await verifier.ensure('upload');
  } catch (error) {
    return true;
  }
}

function clearSession() {
  state.me = null;
  state.authChecked = true;
  state.mode = 'user';
  state.modeRoutes = { admin: 'admin/overview', user: 'user/overview' };
  state.shareConfig = null;
}

function toast(message, type = '') {
  const node = document.createElement('div');
  node.className = `toast ${type}`;
  node.textContent = message;
  toastHost.appendChild(node);
  setTimeout(() => {
    node.style.opacity = '0';
    node.style.transform = 'translateY(6px)';
    node.style.transition = 'all .18s';
    setTimeout(() => node.remove(), 200);
  }, 3200);
}

function errorMessage(error) {
  if (!error) return '未知错误';
  return error.message || String(error);
}

function isLimitError(error) {
  if (!error) return false;
  if (error.status === 429) return true;
  return error.status === 403 && /超过限制|超出限制|内容过多/.test(error.message || '');
}

function isLoginRequiredError(error) {
  return !!error && (error.code === 'LOGIN_REQUIRED' || error.code === 'PASSWORD_SETUP_REQUIRED');
}

/* 额度/登录门槛用可访问的对话框说明原因与下一步，而不是一闪而过的 toast。 */
function handleActionError(error) {
  if (isLimitError(error)) {
    const detail = error.detail && typeof error.detail === 'object' ? error.detail : {};
    const parts = [];
    if (detail.limit) parts.push(`限制：${fmtBytes(detail.limit)}`);
    if (detail.used !== undefined && detail.used !== null) parts.push(`今日已用：${fmtBytes(detail.used)}`);
    openModal({
      title: '超出使用限制',
      body: `<p>${e(errorMessage(error))}</p>${parts.length ? `<div class="inline-note">${parts.map(e).join(' · ')}</div>` : ''}`,
      footer: `<button class="btn btn-primary" type="button" data-close-modal>知道了</button>`,
    });
    return;
  }
  if (isLoginRequiredError(error)) {
    const needsPassword = error.code === 'PASSWORD_SETUP_REQUIRED';
    const hasPassword = !!(state.me && state.me.user && state.me.user.has_password);
    openModal({
      title: needsPassword ? (hasPassword ? '请先修改登录密码' : '请先设置登录密码') : '需要登录',
      body: `<p>${e(errorMessage(error))}</p>`,
      footer: `<button class="btn" type="button" data-close-modal>取消</button><button class="btn btn-primary" type="button" data-action="${needsPassword ? 'go-setup-password' : 'go-login'}">${needsPassword ? (hasPassword ? '去修改密码' : '去设置密码') : '去登录'}</button>`,
    });
    return;
  }
  toast(errorMessage(error), 'error');
}

/* ------------------------------ 路由 ------------------------------ */

const AUTH_PAGE_PATHS = ['login', 'register', 'forgot', 'email-login', 'oauth', 'setup-password'];
const NEXT_ROUTE_KEY = 'fcb_console_next';
const EXTERNAL_NEXT_KEY = 'fcb_console_external_next';

function emptyParams() {
  return new URLSearchParams();
}

function parseHash() {
  const rawHash = location.hash || '';
  if (!rawHash || rawHash === '#' || rawHash === '#/') {
    return { path: '', params: emptyParams() };
  }
  const raw = rawHash.replace(/^#\/?/, '');
  const [path, queryString] = raw.split('?');
  const normalized = path.replace(/\/+$/, '');
  return {
    path: normalized,
    params: new URLSearchParams(queryString || ''),
  };
}

function currentRouteString() {
  return parseHash().path;
}

function rememberNextRoute(path) {
  state.nextRoute = path || '';
  try {
    if (state.nextRoute) sessionStorage.setItem(NEXT_ROUTE_KEY, state.nextRoute);
    else sessionStorage.removeItem(NEXT_ROUTE_KEY);
  } catch (error) { /* 隐私模式下无法使用存储时仅保留内存状态 */ }
}

function normalizeExternalNext(raw) {
  const value = String(raw || '').trim();
  if (value === 'send' || value === '/#/send') return '/#/send';
  if (value === 'home' || value === 'retrieve' || value === '/#/') return '/#/';
  return '';
}

function rememberExternalNext(next) {
  state.externalNext = next || '';
  try {
    if (state.externalNext) sessionStorage.setItem(EXTERNAL_NEXT_KEY, state.externalNext);
    else sessionStorage.removeItem(EXTERNAL_NEXT_KEY);
  } catch (error) { /* 隐私模式下仅保留内存状态 */ }
}

function consumeExternalNext() {
  let next = state.externalNext || '';
  state.externalNext = '';
  try {
    if (!next) next = sessionStorage.getItem(EXTERNAL_NEXT_KEY) || '';
    sessionStorage.removeItem(EXTERNAL_NEXT_KEY);
  } catch (error) { /* 忽略存储异常 */ }
  return normalizeExternalNext(next);
}

function finishAuthNavigation(me, options = {}) {
  const externalNext = consumeExternalNext();
  if (externalNext) {
    window.location.href = externalNext;
    return;
  }
  navigate(consumeNextRoute(me), options);
}

function peekNextRoute() {
  if (state.nextRoute) return state.nextRoute;
  try {
    return sessionStorage.getItem(NEXT_ROUTE_KEY) || '';
  } catch (error) {
    return '';
  }
}

function navigate(path, options = {}) {
  const target = `#/${path}`;
  if (location.hash === target) {
    renderRoute();
    return;
  }
  if (options.replace) {
    try {
      history.replaceState(null, '', target);
      renderRoute();
      return;
    } catch (error) { /* 回退到 hash 赋值 */ }
  }
  location.hash = target;
}

function defaultRouteFor() {
  // 控制台默认进入个人用户空间；管理员需要时通过顶部「管理」切换进入后台。
  return 'user/overview';
}

function navViews(mode) {
  const sections = NAV[mode] || [];
  return sections.flatMap((section) => section.items.map((item) => item[0]));
}

function isValidConsoleRoute(path, me) {
  if (!path || typeof path !== 'string') return false;
  const canonical = ROUTE_ALIASES[path] || path;
  const parts = canonical.split('/');
  if (parts.length < 2) return false;
  const mode = parts[0];
  const view = parts.slice(1).join('/');
  if (!['user', 'admin'].includes(mode)) return false;
  if (mode === 'admin' && !(me && me.is_admin)) return false;
  return navViews(mode).includes(view);
}

function consumeNextRoute(me) {
  const next = peekNextRoute();
  rememberNextRoute('');
  if (next && isValidConsoleRoute(next, me)) return next;
  return defaultRouteFor(me);
}

function redirectToLogin(notice, info = false, nextPath = '') {
  state.me = null;
  state.loginNotice = notice || '';
  state.loginNoticeInfo = !!info;
  if (nextPath) rememberNextRoute(nextPath);
  navigate('login', { replace: true });
}

function goHome() {
  location.href = '/';
}

/* ------------------------------ 认证页 ------------------------------ */

function brandMark(size = 42) {
  const siteIcon = state.config && state.config.site && state.config.site.icon;
  const source = siteIcon || '/console/favicon.png';
  return `<span class="brand-mark" style="width:${size}px;height:${size}px"><img src="${e(source)}" alt=""></span>`;
}

function brandCopy(subtitle) {
  const site = (state.config && state.config.site) || { name: '清羽分享', description: '轻量、安全的文件与文本分享服务' };
  return `<div class="brand-copy"><strong>${e(site.name || '清羽分享')}</strong><span>${e(subtitle || site.description || '')}</span></div>`;
}

function avatarUrl(value) {
  const raw = String(value || '').trim();
  if (!raw) return '';
  if (/^https?:\/\//i.test(raw)) return raw;
  return `https://weavatar.com/avatar/${encodeURIComponent(raw)}?s=96&d=404`;
}

function avatarMark(user, size = 34) {
  const initial = ((user && user.username) || '?').slice(0, 1).toUpperCase();
  const url = avatarUrl(user && user.avatar);
  const style = `width:${size}px;height:${size}px`;
  if (!url) return `<span class="avatar" style="${style}" aria-hidden="true"><span class="avatar-initial">${e(initial)}</span></span>`;
  return `<span class="avatar has-img" style="${style}" aria-hidden="true"><span class="avatar-initial">${e(initial)}</span><img class="avatar-img" src="${e(url)}" alt="" decoding="async" referrerpolicy="no-referrer"></span>`;
}

function setPageTitle(pageTitle) {
  const site = (state.config && state.config.site && state.config.site.name) || '清羽分享';
  document.title = pageTitle ? `${pageTitle} · ${site}` : `${site} · 控制台`;
}

function authHeader(title, subtitle) {
  return `
    <div class="auth-brand">${brandMark()}${brandCopy('控制台')}</div>
    <h1 class="auth-title">${e(title)}</h1>
    <p class="auth-sub">${e(subtitle)}</p>`;
}

function alertBlock(message, info = false) {
  if (!message) return '';
  return `<div class="alert ${info ? 'alert-info' : ''}" role="alert">${e(message)}</div>`;
}

function renderConfigError() {
  setPageTitle('暂时无法连接');
  app.innerHTML = `
    <div class="auth-page">
      <div class="auth-card">
        <div class="auth-brand">${brandMark()}${brandCopy('系统状态')}</div>
        <h1 class="auth-title">暂时无法连接</h1>
        <p class="auth-sub">${e(errorMessage(state.configError || new Error('系统尚未初始化')))}</p>
        <a class="btn btn-primary btn-block" href="/setup">前往初始化</a>
      </div>
    </div>`;
}

function renderLogin(params) {
  const auth = (state.config && state.config.auth) || {};
  const providers = (state.config && state.config.oauth_providers) || [];
  const oauthError = params.get('oauth_error') || '';
  const paramNotice = params.get('notice') || '';
  const notice = oauthError || paramNotice || state.loginNotice || '';
  const noticeInfo = !oauthError && (!!paramNotice || state.loginNoticeInfo);
  state.loginNotice = '';
  state.loginNoticeInfo = false;
  const passwordEnabled = auth.password_login_enabled !== false;
  const emailLoginEnabled = auth.email_login_enabled !== false;
  const smtpReady = !!auth.smtp_verified;
  const loginSubtitle = passwordEnabled
    ? (emailLoginEnabled ? '使用账号密码登录，或选择其他登录方式' : '使用用户名和密码登录，或选择其他登录方式')
    : (providers.length && auth.oauth_login_enabled
      ? '普通用户密码登录已关闭，请使用 OAuth2.0 第三方账号，管理员仍可用密码登录'
      : '普通用户密码登录已关闭，仅管理员可使用密码登录');
  const oauthList = providers.length && auth.oauth_login_enabled
    ? `<div class="auth-divider">或使用 OAuth2.0 / 第三方账号登录</div><div class="oauth-list">${providers.map((provider) => `
        <button type="button" class="oauth-btn" data-action="oauth-start" data-slug="${e(provider.slug)}">
          ${icon('globe')} 使用 ${e(provider.name)} 登录
        </button>`).join('')}</div>`
    : '';
  const actionButtons = [];
  if (auth.register_enabled) {
    const emailRegister = !!(auth.email_register_available && smtpReady);
    actionButtons.push(`<a class="btn btn-block auth-action-btn" href="#/register">${icon('user')}${emailRegister ? '使用邮箱注册' : '注册新账号'}</a>`);
  }
  if (auth.email_code_login_enabled && smtpReady) {
    actionButtons.push(`<a class="btn btn-block auth-action-btn" href="#/email-login">${icon('mail')}使用邮箱验证码登录</a>`);
  }
  const actionHtml = actionButtons.length ? `<div class="auth-actions">${actionButtons.join('')}</div>` : '';
  const links = [];
  if (auth.register_enabled) links.push(`<a href="#/register">注册账号</a>`);
  if (auth.email_code_login_enabled && smtpReady) links.push(`<a href="#/email-login">邮箱验证码登录</a>`);
  if (smtpReady) links.push(`<a href="#/forgot">忘记密码</a>`);

  setPageTitle('登录');
  app.innerHTML = `
    <div class="auth-page">
      <div class="auth-card">
        ${authHeader('登录控制台', loginSubtitle)}
        ${alertBlock(notice, noticeInfo)}
        ${!passwordEnabled ? `<div class="inline-note" style="margin-bottom:16px">普通用户的密码登录已被管理员关闭；管理员账号仍可在此登录。</div>` : ''}
        <form data-form="login" autocomplete="on">
          <div class="field">
            <label for="login-account">${emailLoginEnabled ? '用户名 / 邮箱' : '用户名'}</label>
            <input class="input" id="login-account" name="account" autocomplete="username" placeholder="${emailLoginEnabled ? '用户名、邮箱或管理员账号' : '用户名或管理员账号'}" required>
          </div>
          <div class="field">
            <label for="login-password">密码</label>
            <input class="input" id="login-password" name="password" type="password" autocomplete="current-password" required>
          </div>
          <button class="btn btn-primary btn-block" type="submit">登录</button>
        </form>
        ${oauthList}
        ${actionHtml}
        <div class="auth-links"><span>${links.join(' · ') || '&nbsp;'}</span><a href="/">返回站点</a></div>
      </div>
    </div>`;
}

function renderRegister() {
  const auth = (state.config && state.config.auth) || {};
  if (!auth.register_enabled) {
    navigate('login');
    return;
  }
  const verify = auth.email_register_enabled !== undefined ? !!auth.email_register_enabled : !!auth.email_register_verify;
  const emailAvailable = auth.email_register_available !== false && !!auth.smtp_verified && !!verify;
  const emailNotice = !verify
    ? '管理员未开启邮箱注册。'
    : (!auth.smtp_verified
      ? '邮箱注册需要发送邮箱验证码，管理员尚未完成 SMTP 配置与测试。'
      : '邮箱注册暂不可用，请稍后再试或联系管理员。');
  const providers = (state.config && state.config.oauth_providers) || [];
  const oauthButtons = providers.length && auth.oauth_register_enabled
    ? `<div class="auth-divider">或使用 OAuth2.0 / 第三方账号注册</div><div class="oauth-list">${providers.map((provider) => `
        <button type="button" class="oauth-btn" data-action="oauth-start" data-mode="register" data-slug="${e(provider.slug)}">
          ${icon('globe')} 使用 ${e(provider.name)} 注册
        </button>`).join('')}</div>`
    : '';
  const form = emailAvailable ? `
    <form data-form="register">
      <div class="field">
        <label for="reg-username">用户名</label>
        <input class="input" id="reg-username" name="username" autocomplete="username" placeholder="2-32 位字母、数字或中文" required>
      </div>
      <div class="field">
        <label for="reg-email">邮箱</label>
        <input class="input" id="reg-email" name="email" type="email" autocomplete="email" required>
      </div>
      ${verify ? `
      <div class="field">
        <label for="reg-code">邮箱验证码</label>
        <div class="input-row">
          <input class="input" id="reg-code" name="code" inputmode="numeric" autocomplete="one-time-code" placeholder="6 位数字" required>
          <button class="btn" type="button" data-action="send-code" data-purpose="register" data-email-field="reg-email">获取验证码</button>
        </div>
      </div>` : ''}
      <div class="field">
        <label for="reg-password">密码</label>
        <input class="input" id="reg-password" name="password" type="password" autocomplete="new-password" minlength="${Number(auth.password_min_length || 8)}" required>
        <p class="field-hint">至少 ${Number(auth.password_min_length || 8)} 位</p>
      </div>
      <button class="btn btn-primary btn-block" type="submit">注册并登录</button>
    </form>` : `
    <div class="inline-note">${e(emailNotice)}${providers.length && auth.oauth_register_enabled ? '可使用下方 OAuth2.0 按钮注册并登录。' : ''}</div>`;
  setPageTitle('注册');
  app.innerHTML = `
    <div class="auth-page">
      <div class="auth-card">
        ${authHeader('创建账号', '注册后即可上传、管理文件并查看流量')}
        ${form}
        ${oauthButtons}
        ${!emailAvailable && !oauthButtons ? `<div class="alert">管理员尚未配置可用的注册方式，请稍后再试。</div>` : ''}
        <div class="auth-links"><a href="#/login">已有账号，去登录</a><a href="/">返回站点</a></div>
      </div>
    </div>`;
}

function renderEmailLogin() {
  const auth = (state.config && state.config.auth) || {};
  if (!auth.email_code_login_enabled || !auth.smtp_verified) {
    navigate('login');
    return;
  }
  setPageTitle('邮箱验证码登录');
  app.innerHTML = `
    <div class="auth-page">
      <div class="auth-card">
        ${authHeader('邮箱验证码登录', '无需密码，验证码 10 分钟内有效')}
        <form data-form="email-login">
          <div class="field">
            <label for="email-login-email">邮箱</label>
            <input class="input" id="email-login-email" name="email" type="email" autocomplete="email" required>
          </div>
          <div class="field">
            <label for="email-login-code">验证码</label>
            <div class="input-row">
              <input class="input" id="email-login-code" name="code" inputmode="numeric" autocomplete="one-time-code" required>
              <button class="btn" type="button" data-action="send-code" data-purpose="login" data-email-field="email-login-email">获取验证码</button>
            </div>
          </div>
          <button class="btn btn-primary btn-block" type="submit">登录</button>
        </form>
        <div class="auth-links"><a href="#/login">返回密码登录</a><a href="/">返回站点</a></div>
      </div>
    </div>`;
}

function renderForgot() {
  const auth = (state.config && state.config.auth) || {};
  if (!auth.smtp_verified) {
    navigate('login');
    return;
  }
  setPageTitle('重置密码');
  app.innerHTML = `
    <div class="auth-page">
      <div class="auth-card">
        ${authHeader('重置密码', '通过注册邮箱验证码设置新密码')}
        <form data-form="forgot">
          <div class="field">
            <label for="forgot-email">注册邮箱</label>
            <input class="input" id="forgot-email" name="email" type="email" autocomplete="email" required>
          </div>
          <div class="field">
            <label for="forgot-code">验证码</label>
            <div class="input-row">
              <input class="input" id="forgot-code" name="code" inputmode="numeric" required>
              <button class="btn" type="button" data-action="send-code" data-purpose="reset" data-email-field="forgot-email">获取验证码</button>
            </div>
          </div>
          <div class="field">
            <label for="forgot-password">新密码</label>
            <input class="input" id="forgot-password" name="password" type="password" autocomplete="new-password" required>
          </div>
          <button class="btn btn-primary btn-block" type="submit">重置并登录</button>
        </form>
        <div class="auth-links"><a href="#/login">返回登录</a><a href="/">返回站点</a></div>
      </div>
    </div>`;
}

function renderSetupPassword() {
  const auth = (state.config && state.config.auth) || {};
  const user = (state.me && state.me.user) || {};
  const changing = !!user.has_password;
  const minLength = Number(auth.password_min_length || 8);
  const title = changing ? '修改登录密码' : '设置登录密码';
  const subtitle = changing
    ? '管理员要求你在继续使用前修改临时密码'
    : '第三方账号注册成功。设置密码后，也可以使用用户名或邮箱登录';
  setPageTitle(title);
  app.innerHTML = `
    <div class="auth-page">
      <div class="auth-card">
        ${authHeader(title, subtitle)}
        <div class="alert alert-info" role="status">
          ${changing ? '修改完成前只能访问本页面，其他功能暂不可用。' : '为保护账号安全，完成设置前只能访问本页面。'}
        </div>
        <form data-form="setup-password">
          ${changing ? `
          <div class="field">
            <label for="setup-current">当前密码 / 临时密码</label>
            <input class="input" id="setup-current" name="current_password" type="password" autocomplete="current-password" required>
          </div>` : ''}
          <div class="field">
            <label for="setup-new">新密码</label>
            <input class="input" id="setup-new" name="new_password" type="password" autocomplete="new-password" minlength="${minLength}" required>
            <p class="field-hint">至少 ${minLength} 位${changing ? '，不能与临时密码相同' : ''}</p>
          </div>
          <div class="field">
            <label for="setup-confirm">确认新密码</label>
            <input class="input" id="setup-confirm" name="confirm" type="password" autocomplete="new-password" minlength="${minLength}" required>
          </div>
          <button class="btn btn-primary btn-block" type="submit">${changing ? '保存新密码并进入控制台' : '保存密码并进入控制台'}</button>
        </form>
        <div class="auth-links"><a href="#" data-action="logout">退出登录</a><a href="/">返回站点</a></div>
      </div>
    </div>`;
}

async function renderOAuth(params) {
  const ticket = params.get('ticket');
  const bound = params.get('bound');
  const oauthError = params.get('oauth_error');
  if (oauthError) {
    renderLogin(new URLSearchParams({ oauth_error: oauthError }));
    return;
  }
  if (!ticket) {
    renderLogin(new URLSearchParams({ oauth_error: 'OAuth 回调缺少票据' }));
    return;
  }
  app.innerHTML = `<div class="loading-page"><span class="spinner dark"></span></div>`;
  try {
    const detail = await api('/auth/oauth/exchange', { method: 'POST', body: { ticket }, auth: false });
    state.me = { user: detail.user, is_admin: detail.is_admin };
    state.authChecked = true;
    history.replaceState(null, '', '#/login');
    if (detail.user && detail.user.must_change_password) {
      toast(
        detail.user.has_password
          ? '请先修改临时密码'
          : '账号已创建，请设置一个登录密码',
        'success',
      );
      navigate('setup-password');
      return;
    }
    if (bound) {
      toast('第三方账号已绑定', 'success');
      navigate('user/settings');
    } else {
      const externalNext = consumeExternalNext();
      if (externalNext) {
        window.location.href = externalNext;
        return;
      }
      toast('登录成功', 'success');
      navigate(consumeNextRoute(state.me));
    }
  } catch (error) {
    renderLogin(new URLSearchParams({ oauth_error: error.message }));
  }
}

/* ------------------------------ 外壳 ------------------------------ */

const NAV = {
  user: [
    {
      label: '用户空间',
      items: [
        ['overview', '用户概览', 'home'],
        ['upload', '快捷上传', 'upload'],
        ['files', '我的文件', 'folder'],
        ['records', '操作日志', 'list'],
      ],
    },
    {
      label: '个人中心',
      items: [
        ['profile', '个人信息', 'user'],
      ],
    },
  ],
  admin: [
    {
      label: '运营概览',
      items: [
        ['overview', '概览数据', 'home'],
        ['system/overview', '系统配置', 'server'],
        ['users', '用户管理', 'users'],
        ['files', '文件管理', 'folder'],
      ],
    },
    {
      label: '日志审计',
      items: [
        ['system/audit', '系统日志', 'list'],
        ['access-logs', '存取日志', 'download'],
        ['log-policy', '保存策略', 'clock'],
      ],
    },
    {
      label: '站点配置',
      items: [
        ['site', '站点外观', 'edit'],
        ['storage', '存储策略', 'drive'],
        ['quotas', '额度策略', 'gauge'],
        ['geo', '地理解析', 'globe'],
      ],
    },
    {
      label: '登录验证',
      items: [
        ['auth', '验证策略', 'key'],
        ['email', '邮件服务', 'mail'],
        ['oauth', '三方接入', 'globe'],
        ['captcha', '人机验证', 'shield'],
        ['access-control', '访问控制', 'shield'],
        ['ip-blacklist', 'IP黑名单', 'list'],
      ],
    },
  ],
};

const TITLES = {
  'user/overview': ['用户概览', '当前账号的用量、文件与最近动态'],
  'user/upload': ['快捷上传', '上传文件或文本并生成取件码'],
  'user/files': ['我的文件', '查看并管理归你负责的文件与文本分享'],
  'user/records': ['操作日志', '仅显示当前账号自己的操作日志'],
  'user/profile': ['个人信息', '头像、账号资料、安全设置与登录会话'],
  'admin/overview': ['概览数据', '站点运行状态、近 7 日趋势与防护状态'],
  'admin/system/overview': ['系统配置', '运行环境、组件状态与可选 Redis 缓存'],
  'admin/users': ['用户管理', '账号、状态与每日配额'],
  'admin/files': ['文件管理', '全站分享与归属追溯'],
  'admin/system/audit': ['系统日志', '操作审计查询与自动清理记录'],
  'admin/access-logs': ['存取日志', '文件存储与取件记录，可快捷下载仍有效的文件'],
  'admin/log-policy': ['保存策略', '日志保留周期与自动清理'],
  'admin/site': ['站点外观', '站点信息、公开页外观、站点公告与自定义代码'],
  'admin/storage': ['存储策略', '上传限制、取件次数、存储时间硬上限与存储后端'],
  'admin/quotas': ['额度策略', '分别设置游客与登录用户的每日上传 / 下载额度'],
  'admin/geo': ['地理解析', '内置 IPv4 / IPv6 归属地库与启用状态'],
  'admin/auth': ['验证策略', '准入、注册、会话与频率限制'],
  'admin/email': ['邮件服务', 'SMTP 配置、验证码策略与测试邮件'],
  'admin/oauth': ['三方接入', 'OAuth2 / OIDC 服务商与回调配置'],
  'admin/captcha': ['人机验证', 'Cap 与极验 GeeTest v4 限频验证配置'],
  'admin/access-control': ['访问控制', '自动封禁策略'],
  'admin/ip-blacklist': ['IP黑名单', '手动 IP / CIDR 黑名单与自动拉黑记录'],
  'admin/notice': ['站点外观', '站点信息、公开页外观、站点公告与自定义代码'],
  'admin/custom': ['站点外观', '站点信息、公开页外观、站点公告与自定义代码'],
};

const ROUTE_ALIASES = {
  'user/settings': 'user/profile',
  'admin/settings': 'admin/auth',
  'admin/profile': 'user/profile',
  'admin/advanced': 'admin/site',
  'admin/notice': 'admin/site',
  'admin/custom': 'admin/site',
  'admin/logs': 'admin/system/audit',
  'admin/blacklist': 'admin/access-control',
  'admin/system': 'admin/system/overview',
  'admin/local': 'admin/overview',
};

function scrollActiveNavIntoView() {
  const nav = document.querySelector('.sidebar .nav');
  const active = nav && nav.querySelector('button.active');
  if (!nav || !active || nav.scrollHeight <= nav.clientHeight + 1) return;
  const navRect = nav.getBoundingClientRect();
  const activeRect = active.getBoundingClientRect();
  if (activeRect.top < navRect.top) {
    nav.scrollTop -= navRect.top - activeRect.top + 8;
  } else if (activeRect.bottom > navRect.bottom) {
    nav.scrollTop += activeRect.bottom - navRect.bottom + 8;
  }
}

function shellMeta(mode, view) {
  return TITLES[`${mode}/${view}`] || (view === '__not_found__' ? ['页面不存在', '没有找到这个控制台页面'] : ['控制台', '']);
}

function sidebarUserHtml(mode) {
  const me = state.me || { user: {} };
  const user = me.user || {};
  const role = mode === 'admin' ? '管理员 · 管理界面' : (user.role === 'admin' ? '管理员 · 用户界面' : '普通用户');
  return `${avatarMark(user, 36)}<div><strong>${e(user.username || '未登录')}</strong><span>${role}</span></div>`;
}

function shellBrandSignature() {
  const site = (state.config && state.config.site) || {};
  const me = state.me || {};
  const user = me.user || {};
  return [site.name || '', site.icon || '', site.description || '', user.username || '', user.avatar || '', user.role || '', me.is_admin ? '1' : '0'].join('|');
}

function shell(mode, view, content) {
  const me = state.me || { user: {}, is_admin: false };
  const navSections = NAV[mode] || NAV.user;
  const [title, subtitle] = shellMeta(mode, view);
  state.shellBrandSignature = shellBrandSignature();
  const modeSwitch = me.is_admin ? `
    <div class="workspace-switch">
      <div class="mode-switch" role="group" aria-label="切换用户界面与管理界面">
        <button type="button" class="${mode === 'admin' ? 'active' : ''}" data-mode="admin" aria-pressed="${mode === 'admin'}" title="管理界面：全站用户、文件与配置">管理</button>
        <button type="button" class="${mode === 'user' ? 'active' : ''}" data-mode="user" aria-pressed="${mode === 'user'}" title="用户界面：我的文件、上传与记录">用户</button>
      </div>
    </div>` : '';
  const navHtml = navSections.map((section) => `
    <div class="nav-group">
      <p class="nav-label">${e(section.label)}</p>
      ${section.items.map(([key, label, iconName]) => `
        <button type="button" class="${key === view ? 'active' : ''}" data-nav="${mode}/${key}"${key === view ? ' aria-current="page"' : ''}>
          ${icon(iconName)}<span>${e(label)}</span>
        </button>`).join('')}
    </div>`).join('');
  setPageTitle(title);
  if (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
    window.requestAnimationFrame(scrollActiveNavIntoView);
  }

  return `
    <div class="app-shell" data-mode="${mode}">
      <div class="sidebar-overlay" data-action="close-sidebar" hidden></div>
      <aside class="sidebar" id="sidebar" aria-label="${mode === 'admin' ? '管理控制台侧栏' : '用户控制台侧栏'}">
        <div class="sidebar-brand">
          ${brandMark(36)}
          ${brandCopy(mode === 'admin' ? '管理界面' : '用户界面')}
        </div>
        ${modeSwitch}
        <nav class="nav" aria-label="控制台导航">
          ${navHtml}
        </nav>
        <div class="sidebar-footer">
          <div class="sidebar-user">${sidebarUserHtml(mode)}</div>
        </div>
      </aside>
      <div class="main">
        <header class="topbar">
          <button class="icon-btn menu-btn" id="sidebar-toggle" type="button" data-action="open-sidebar" aria-label="打开菜单" aria-controls="sidebar" aria-expanded="false">${icon('menu')}</button>
          <div class="title-block">
            <div class="breadcrumb">清羽分享 <span>/</span> ${mode === 'admin' ? '管理界面' : '用户界面'}</div>
            <h1>${e(title)}</h1>
            ${subtitle ? `<p>${e(subtitle)}</p>` : ''}
          </div>
          <div class="topbar-actions">
            <button class="icon-btn theme-toggle" type="button" data-action="toggle-theme" aria-label="切换亮暗主题" title="切换亮暗主题">${icon(document.documentElement.classList.contains('dark') ? 'sun' : 'moon')}</button>
            <button class="btn btn-sm" type="button" data-action="reload" aria-label="刷新当前页面">${icon('refresh')}<span class="action-label">刷新</span></button>
            <button class="btn btn-sm" type="button" data-action="back-site" aria-label="返回站点">${icon('home')}<span class="action-label">站点</span></button>
            <button class="btn btn-sm" type="button" data-action="logout" aria-label="退出登录">${icon('logout')}<span class="action-label">退出</span></button>
          </div>
        </header>
        ${mode === 'admin' ? '<div class="update-banner-slot" id="admin-update-banner" hidden></div>' : ''}
        <main class="content" id="view-root">${content}</main>
      </div>
    </div>`;
}

function updateShellChrome(mode, view) {
  const shellEl = app.querySelector('.app-shell');
  if (!shellEl) return;
  const [title, subtitle] = shellMeta(mode, view);
  setPageTitle(title);
  const block = shellEl.querySelector('.title-block');
  if (block) {
    const heading = block.querySelector('h1');
    if (heading) heading.textContent = title;
    let description = block.querySelector('p');
    if (subtitle) {
      if (!description) {
        description = document.createElement('p');
        block.appendChild(description);
      }
      description.textContent = subtitle;
    } else if (description) {
      description.remove();
    }
  }
  shellEl.querySelectorAll('[data-nav]').forEach((button) => {
    const isActive = button.dataset.nav === `${mode}/${view}`;
    button.classList.toggle('active', isActive);
    if (isActive) button.setAttribute('aria-current', 'page');
    else button.removeAttribute('aria-current');
  });
  shellEl.querySelectorAll('.mode-switch [data-mode]').forEach((button) => {
    const isActive = button.dataset.mode === mode;
    button.classList.toggle('active', isActive);
    button.setAttribute('aria-pressed', isActive ? 'true' : 'false');
  });
  if (state.shellBrandSignature !== shellBrandSignature()) {
    state.shellBrandSignature = shellBrandSignature();
    const brand = shellEl.querySelector('.sidebar-brand');
    if (brand) brand.innerHTML = `${brandMark(36)}${brandCopy(mode === 'admin' ? '管理界面' : '用户界面')}`;
    const userBox = shellEl.querySelector('.sidebar-user');
    if (userBox) userBox.innerHTML = sidebarUserHtml(mode);
  }
}

// 控制台局部刷新：侧栏与顶栏保持挂载，只替换右侧内容区，
// 这样切换菜单时侧栏导航的滚动位置不会回到顶部。
function renderShell(mode, view, content) {
  const shellEl = app.querySelector('.app-shell');
  const root = app.querySelector('#view-root');
  if (shellEl && root && shellEl.dataset.mode === mode) {
    root.innerHTML = content;
    updateShellChrome(mode, view);
    if (typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function') {
      window.requestAnimationFrame(scrollActiveNavIntoView);
    }
    return;
  }
  app.innerHTML = shell(mode, view, content);
}

function loadingBlock(label = '正在加载...') {
  return `<div class="loading-page"><span class="spinner dark"></span><span style="margin-left:10px">${e(label)}</span></div>`;
}

function errorBlock(error) {
  return `<div class="card"><div class="card-body"><div class="empty">
    <span class="empty-mark" aria-hidden="true">${icon('x', 20)}</span>
    <strong>加载失败</strong>
    <span>${e(errorMessage(error))}</span>
  </div></div></div>`;
}

function emptyBlock(title, hint = '', iconName = 'folder') {
  return `<div class="empty">
    <span class="empty-mark" aria-hidden="true">${icon(iconName, 20)}</span>
    <strong>${e(title)}</strong>${hint ? `<span>${e(hint)}</span>` : ''}
  </div>`;
}

/* ------------------------------ 渲染入口 ------------------------------ */

function onAvatarError(event) {
  const target = event.target;
  if (!(target instanceof HTMLImageElement) || !target.classList.contains('avatar-img')) return;
  const wrap = target.parentElement;
  if (wrap) wrap.classList.remove('has-img');
  target.remove();
}

async function boot() {
  document.addEventListener('click', onClick);
  document.addEventListener('submit', onSubmit);
  document.addEventListener('change', onChange);
  document.addEventListener('keydown', onKeyDown);
  document.addEventListener('error', onAvatarError, true);
  bindTruncateTooltips();
  window.addEventListener('hashchange', () => renderRoute());
  try {
    state.config = await api('/auth/config', { auth: false });
    applySiteBranding();
  } catch (error) {
    state.configError = error;
  }
  renderRoute();
}

function applySiteBranding() {
  const site = state.config && state.config.site;
  if (!site) return;
  if (site.name) setPageTitle('');
  if (site.icon) {
    const link = document.querySelector('link[rel="icon"]');
    if (link) link.setAttribute('href', site.icon);
  }
}

async function ensureMe() {
  if (state.me) return state.me;
  if (state.authChecked) return null;
  try {
    const me = await api('/auth/me', { skipAuthRedirect: true });
    state.me = me;
    state.authChecked = true;
    return me;
  } catch (error) {
    if (error.status === 401) clearSession();
    return null;
  }
}

function renderNotFound(mode, path) {
  state.mode = mode;
  const target = `${mode}/overview`;
  renderShell(mode, '__not_found__', `
    <div class="card not-found-card">
      <div class="empty">
        <span class="empty-mark">${icon('search', 24)}</span>
        <strong>页面不存在</strong>
        <p>没有找到路由 <code>#/${e(path)}</code>，它可能已被移动或输入有误。</p>
        <div class="toolbar" style="justify-content:center;margin:16px 0 0">
          <button class="btn btn-primary" type="button" data-nav="${target}">${icon('home')}返回${mode === 'admin' ? '概览数据' : '概览'}</button>
        </div>
      </div>
    </div>`);
}

let renderSeq = 0;

async function renderRoute() {
  hideTruncateTooltip();
  const seq = ++renderSeq;
  const { path, params } = parseHash();
  const externalNext = normalizeExternalNext(params.get('next'));
  if (externalNext) rememberExternalNext(externalNext);
  if (path === 'oauth') {
    await renderOAuth(params);
    return;
  }
  if (!state.config) {
    if (!state.configError) {
      try {
        state.config = await api('/auth/config', { auth: false });
        applySiteBranding();
      } catch (error) {
        state.configError = error;
      }
    }
    if (seq !== renderSeq) return;
    if (!state.config) {
      renderConfigError();
      return;
    }
  }
  if (!path) {
    const me = await ensureMe();
    if (seq !== renderSeq) return;
    if (!me) {
      navigate('login', { replace: true });
      return;
    }
    if (me.user && me.user.must_change_password) {
      navigate('setup-password', { replace: true });
      return;
    }
    finishAuthNavigation(me, { replace: true });
    return;
  }
  if (path === 'setup-password') {
    const me = await ensureMe();
    if (seq !== renderSeq) return;
    if (!me) {
      redirectToLogin('请先登录后继续', true);
      return;
    }
    if (!me.user || !me.user.must_change_password) {
      finishAuthNavigation(me, { replace: true });
      return;
    }
    renderSetupPassword();
    return;
  }
  if (['login', 'register', 'forgot', 'email-login'].includes(path)) {
    // Cookie 有效时直接跳过登录页；未登录时 ensureMe 返回 null。
    const me = await ensureMe();
    if (seq !== renderSeq) return;
    if (me) {
      if (me.user && me.user.must_change_password) {
        navigate('setup-password', { replace: true });
        return;
      }
      finishAuthNavigation(me, { replace: true });
      return;
    }
    if (path === 'register') {
      renderRegister();
      return;
    }
    if (path === 'forgot') {
      renderForgot();
      return;
    }
    if (path === 'email-login') {
      renderEmailLogin();
      return;
    }
    renderLogin(params);
    return;
  }
  if (!state.me) {
    const me = await ensureMe();
    if (seq !== renderSeq) return;
    if (!me) {
      const hadNotice = !!state.loginNotice;
      const notice = hadNotice ? state.loginNotice : '请先登录后继续';
      redirectToLogin(notice, hadNotice ? state.loginNoticeInfo : true, currentRouteString());
      return;
    }
  }
  if (state.me.user && state.me.user.must_change_password) {
    navigate('setup-password', { replace: true });
    return;
  }
  const parts = path.split('/');
  const mode = parts[0];
  const view = parts.slice(1).join('/');
  if (!['user', 'admin'].includes(mode)) {
    renderNotFound(state.me.is_admin ? 'admin' : 'user', path);
    return;
  }
  if (mode === 'admin' && !state.me.is_admin) {
    toast('当前账号没有管理员权限', 'error');
    navigate('user/overview', { replace: true });
    return;
  }
  if (!view) {
    navigate(`${mode}/overview`, { replace: true });
    return;
  }
  const routeKeyName = `${mode}/${view}`;
  if (ROUTE_ALIASES[routeKeyName]) {
    if (routeKeyName === 'admin/local') toast('本地文件分享功能已移除', 'success');
    navigate(ROUTE_ALIASES[routeKeyName], { replace: true });
    return;
  }
  if (!navViews(mode).includes(view)) {
    renderNotFound(mode, path);
    return;
  }
  state.mode = mode;
  state.modeRoutes[mode] = `${path}${params.toString() ? `?${params.toString()}` : ''}`;
  const routeKey = `${path}?${params.toString()}`;
  const shouldScroll = state.lastScrollKey !== routeKey;
  renderShell(mode, view, loadingBlock());
  try {
    const content = await buildView(mode, view, params);
    if (seq !== renderSeq) return;
    renderShell(mode, view, content);
    syncAuthSwitchLocks(app);
    if (state.uploadTask) syncChunkPanel();
    if (mode === 'admin') {
      renderUpdateBanner();
      renderUpdateCard();
      void loadUpdateNotice(false);
    }
    if (shouldScroll) {
      state.lastScrollKey = routeKey;
      if (typeof window !== 'undefined' && typeof window.scrollTo === 'function') {
        window.scrollTo({ top: 0, behavior: 'auto' });
      }
    }
  } catch (error) {
    if (seq !== renderSeq) return;
    if (error && error.status === 401) return;
    if (error && error.code === 'PASSWORD_SETUP_REQUIRED') {
      if (state.me && state.me.user) state.me.user.must_change_password = true;
      navigate('setup-password', { replace: true });
      return;
    }
    renderShell(mode, view, errorBlock(error));
  }
}

async function buildView(mode, view, params) {
  if (mode === 'user') {
    if (view === 'overview') return userOverviewHtml(await api('/user/overview'));
    if (view === 'upload') return userUploadHtml(await fetchShareConfig(true));
    if (view === 'files') return userFilesHtml(await fetchUserFiles());
    if (view === 'records') return userRecordsHtml(await fetchUserRecords());
    if (view === 'profile') {
      const [oauth, overview] = await Promise.all([api('/user/oauth-accounts'), api('/user/overview')]);
      return userProfileHtml(oauth, overview);
    }
    throw new Error(`未知页面：${view}`);
  }
  if (view === 'overview') return adminOverviewHtml(await api('/admin/console/overview'));
  if (view === 'users') return adminUsersHtml(await fetchAdminUsers());
  if (view === 'files') return adminFilesHtml(await fetchAdminFiles());
  if (view === 'site') {
    const [auth, cfg] = await Promise.all([api('/admin/auth-settings'), api('/admin/config/get')]);
    return adminSiteHtml(auth, cfg);
  }
  if (view === 'storage') {
    const [auth, cfg] = await Promise.all([api('/admin/auth-settings'), api('/admin/config/get')]);
    return adminStorageHtml(auth, cfg);
  }
  if (view === 'quotas') return adminQuotaPolicyHtml(await api('/admin/auth-settings'));
  if (view === 'auth') return adminAuthHtml(await api('/admin/auth-settings'));
  if (view === 'email') return adminEmailHtml(await api('/admin/auth-settings'));
  if (view === 'oauth') return adminOAuthHtml(await api('/admin/oauth-providers'));
  if (view === 'captcha') return adminCaptchaHtml(await api('/admin/auth-settings'));
  if (view === 'access-control') return adminAccessControlHtml(await api('/admin/auth-settings'));
  if (view === 'ip-blacklist') return adminIPBlacklistHtml(await fetchAdminBlacklist());
  if (view === 'geo') {
    const [ip, auth] = await Promise.all([api('/admin/ip2region/status'), api('/admin/auth-settings')]);
    return adminGeoHtml(ip, auth);
  }
  if (view === 'system/overview') {
    const [status, auth] = await Promise.all([api('/admin/system/status'), api('/admin/auth-settings')]);
    return adminSystemOverviewHtml(status, auth);
  }
  if (view === 'system/audit') return adminAuditHtml(await fetchAdminLogs());
  if (view === 'access-logs') return adminAccessLogsHtml(await fetchAdminAccessLogs());
  if (view === 'log-policy') return adminLogPolicyHtml(await api('/admin/system/status'));
  throw new Error(`未知页面：${view}`);
}

/* ------------------------------ 列表状态 ------------------------------ */

function listState(key, defaults) {
  if (!state.lists[key]) state.lists[key] = { ...defaults };
  return state.lists[key];
}

function queryString(values) {
  const params = new URLSearchParams();
  Object.entries(values).forEach(([key, value]) => {
    if (value !== '' && value !== null && value !== undefined) params.set(key, value);
  });
  return params.toString();
}

async function fetchUserFiles() {
  const list = listState('user/files', { page: 1, size: 20, keyword: '', status: '' });
  return api(`/user/files?${queryString(list)}`);
}

async function fetchUserRecords() {
  const list = listState('user/records', { page: 1, size: 20 });
  return api(`/user/records?${queryString(list)}`);
}

async function fetchAdminBlacklist() {
  const list = listState('admin/blacklist', { page: 1, size: 20, keyword: '', source: '' });
  return api(`/admin/ip-blacklist?${queryString(list)}`);
}

async function fetchAdminUsers() {
  const list = listState('admin/users', { page: 1, size: 20, keyword: '', status: '', role: '' });
  return api(`/admin/users?${queryString(list)}`);
}

async function fetchAdminFiles() {
  const list = listState('admin/files', { page: 1, size: 20, keyword: '', status: '', owner: '' });
  return api(`/admin/file/list?${queryString({ ...list, sort_by: 'created_at', sort_order: 'desc' })}`);
}

async function fetchAdminLogs() {
  const list = listState('admin/logs', { page: 1, size: 20, kind: '', status: '', keyword: '', ip: '', region: '', date_from: '', date_to: '' });
  return api(`/admin/logs?${queryString(list)}`);
}

async function fetchAdminAccessLogs() {
  const list = listState('admin/access-logs', { page: 1, size: 20, kind: '', status: '', keyword: '', ip: '', region: '', date_from: '', date_to: '' });
  return api(`/admin/access-logs?${queryString(list)}`);
}

async function fetchShareConfig(force = false) {
  if (!state.shareConfig || force) {
    const data = await api('/api/v1/config', { auth: false });
    state.shareConfig = data.config || {};
  }
  return state.shareConfig;
}

/* ------------------------------ 通用片段 ------------------------------ */

function statCard(label, value, sub = '', accent = false, iconName = '') {
  return `<div class="stat ${accent ? 'accent' : ''}">
    <div class="stat-label">${iconName ? icon(iconName) : ''}${e(label)}</div>
    <div class="stat-value">${e(value)}</div>
    ${sub ? `<div class="stat-sub">${e(sub)}</div>` : ''}
  </div>`;
}

function badge(text, cls = '') {
  return `<span class="badge ${cls}">${e(text)}</span>`;
}

function userStatusBadge(user) {
  if (user.status === 'disabled') return badge('已禁用', 'danger');
  return badge('正常', 'success');
}

function isLocked(user) {
  const date = parseDate(user.locked_until);
  return !!date && date.getTime() > Date.now();
}

function quotaBar(label, used, limit, formatter = fmtBytes) {
  const hasLimit = Number(limit) > 0;
  const percent = hasLimit ? Math.min(100, (Number(used || 0) / Number(limit)) * 100) : 0;
  const cls = percent >= 90 ? 'danger' : percent >= 70 ? 'warn' : '';
  return `<div class="quota-row">
    <div class="quota-top"><span>${e(label)}</span><span><strong>${formatter(used)}</strong> / ${hasLimit ? formatter(limit) : '不限'}</span></div>
    <div class="progress ${cls}"><span style="width:${percent}%"></span></div>
  </div>`;
}

function pager(data, listKey) {
  const total = Number(data.total || 0);
  const page = Number(data.page || 1);
  const size = Number(data.size || 20);
  const pages = Math.max(1, Math.ceil(total / size));
  return `<div class="pager">
    <span>共 ${total.toLocaleString('zh-CN')} 条 · 第 ${page} / ${pages} 页</span>
    <div class="pager-actions">
      <button class="btn btn-sm" type="button" data-action="page" data-list="${listKey}" data-page="${page - 1}" ${page <= 1 ? 'disabled' : ''}>${icon('arrowLeft')}上一页</button>
      <button class="btn btn-sm" type="button" data-action="page" data-list="${listKey}" data-page="${page + 1}" ${page >= pages ? 'disabled' : ''}>下一页${icon('arrowRight')}</button>
    </div>
  </div>`;
}

function displayRegion(region) {
  const raw = String(region == null ? '' : region).trim();
  if (!raw) return '';
  const fields = raw.replace(/\|/g, ' ').split(/\s+/).filter((part) => {
    if (!part || part === '0' || part === '-') return false;
    const lower = part.toLowerCase();
    return lower !== 'unknown' && !lower.startsWith('reserved');
  });
  const cleaned = [];
  fields.forEach((part) => {
    if (!cleaned.length || cleaned[cleaned.length - 1] !== part) cleaned.push(part);
  });
  return cleaned.length ? cleaned.join(' ') : '保留地址';
}

function ipRegionCell(ip, region) {
  const value = String(ip || '').trim();
  const label = displayRegion(region);
  const parts = [];
  if (value) parts.push(`<span class="tag tag-ip mono" data-tooltip-full="${e(value)}">${e(value)}</span>`);
  if (label) parts.push(`<span class="tag tag-region cell-ellipsis" data-tooltip-full="${e(label)}">${e(label)}</span>`);
  return parts.length ? `<div class="ip-region-cell">${parts.join('')}</div>` : '<span class="cell-sub">—</span>';
}

function overviewStatus(label, value, tone = '') {
  return `<div class="status-chip ${tone ? `is-${tone}` : ''}">
    <span class="status-chip-label">${e(label)}</span>
    <strong>${e(value)}</strong>
  </div>`;
}

function logRows(rows) {
  if (!rows || !rows.length) return `<tr><td colspan="7">${emptyBlock('暂无记录')}</td></tr>`;
  return rows.map((row) => `<tr>
    <td class="cell-sub nowrap">${fmtDateTime(row.created_at)}</td>
    <td class="nowrap">${kindBadge(row.kind)}</td>
    <td class="nowrap">${ellipsisText(row.username || '游客', '', '140px')}</td>
    <td class="col-truncate">${fileCell(row.file_name || row.detail || '—', row.file_code || '')}</td>
    <td class="nowrap">${row.file_size ? fmtBytes(row.file_size) : '—'}</td>
    <td class="nowrap">${ipRegionCell(row.ip, row.region)}</td>
    <td class="nowrap">${row.status === 'ok' ? badge('成功', 'success') : badge('失败', 'danger')}</td>
  </tr>`).join('');
}

function kindBadge(kind) {
  const map = {
    upload: ['上传', 'accent'],
    download: ['下载', 'success'],
    login: ['登录', ''],
    register: ['注册', ''],
    renew: ['续期', 'warning'],
    file_renew: ['分享续期', 'warning'],
    file_delete: ['删除文件', 'danger'],
    ip_blacklist: ['IP 拉黑', 'danger'],
    password_reset: ['重置密码', 'warning'],
    oauth_bind: ['绑定', ''],
    admin_user_create: ['创建用户', ''],
    admin_user_update: ['修改用户', ''],
    admin_user_renew: ['用户续期', 'warning'],
    admin_user_delete: ['删除用户', 'danger'],
    admin_password_reset: ['重置用户密码', 'warning'],
    admin_username_change: ['管理员改名', 'warning'],
    admin_user_unlock: ['解除锁定', ''],
    admin_ip_blacklist_add: ['添加黑名单', 'danger'],
    admin_ip_blacklist_remove: ['移除黑名单', ''],
  };
  const [label, cls] = map[kind] || [kind || '事件', ''];
  return badge(label, cls);
}

/* ------------------------------ 用户端 ------------------------------ */

function userOverviewHtml(data) {
  const account = data.user || {};
  const usage = data.usage || { usage: {}, limits: {}, lifetime: {} };
  const used = usage.usage || {};
  const limits = usage.limits || {};
  const lifetime = usage.lifetime || {};
  const held = data.held_files || {};
  const personalAdmin = !!(data.personal_admin || (data.is_admin && Number(account.id) === 0));
  const scopeCard = personalAdmin ? `
        <div class="card mini-stat"><div class="card-body">
          <div class="stat-label">${icon('shield')} 账号类型</div>
          <div class="stat-value" style="font-size:18px">管理员账户</div>
          <div class="stat-sub">内置管理员 · 账号永久有效</div>
        </div></div>` : `
        <div class="card mini-stat"><div class="card-body">
          <div class="stat-label">${icon('shield')} 账号状态</div>
          <div class="stat-value" style="font-size:18px">永久有效</div>
          <div class="stat-sub">账号不会过期；文件分享仍按有效期清理</div>
        </div></div>`;
  const sideCard = personalAdmin ? `
        <div class="card">
          <div class="card-head"><div><h2>用户快捷入口</h2><p>个人操作与全站管理分开，避免误操作</p></div></div>
          <div class="card-body">
            <div class="toolbar" style="margin:0">
              <button class="btn btn-sm" type="button" data-nav="user/upload">${icon('upload')}上传文件</button>
              <button class="btn btn-sm" type="button" data-nav="user/files">${icon('folder')}我的文件</button>
              <button class="btn btn-sm" type="button" data-nav="user/records">${icon('list')}我的记录</button>
            </div>
            <div class="inline-note" style="margin-top:14px">
              管理员上传的文件归属「管理员」用户界面，不会出现在其他用户的文件列表中；可在管理界面「文件管理」中按责任人检索。管理员账号永久有效，密码在「个人信息」中修改。
            </div>
          </div>
        </div>` : `
        <div class="card">
          <div class="card-head"><div><h2>账号与文件有效期</h2><p>账号永久有效，文件分享仍禁止永久</p></div></div>
          <div class="card-body">
            <dl class="kv">
              <dt>账号有效期</dt><dd>永久有效</dd>
              <dt>分享有效期</dt><dd>按创建时设置，到期自动清理</dd>
              <dt>取件次数</dt><dd>达到上限后自动失效</dd>
              <dt>分享续期</dt><dd>可在「我的文件」中续期，单次天数不超过存储时间硬上限，续期后硬上限从续期时刻重新计算</dd>
            </dl>
            <div style="margin-top:16px">
              <button class="btn btn-primary" type="button" data-nav="user/files">${icon('folder')}查看我的文件</button>
            </div>
          </div>
        </div>`;
  return `
    <div class="stack">
      <div class="page-tag-row">
        <span class="tag ${personalAdmin ? 'tag-accent' : ''}">${personalAdmin ? '管理员账户' : '普通用户'}</span>
        <span class="tag">仅展示本人数据</span>
        <span class="tag">上传与下载记录保留 ${Number((state.config && state.config.auth && state.config.auth.log_retention_days) || 90)} 天</span>
      </div>
      <div class="stat-grid">
        ${statCard('今日上传流量', fmtBytes(used.upload_bytes), limits.upload_bytes ? `上限 ${fmtBytes(limits.upload_bytes)}` : '不限流量', true, 'upload')}
        ${statCard('今日下载流量', fmtBytes(used.download_bytes), limits.download_bytes ? `上限 ${fmtBytes(limits.download_bytes)}` : '不限流量', false, 'download')}
        ${statCard('今日上传次数', fmtCount(used.upload_count), limits.upload_count ? `上限 ${fmtCount(limits.upload_count)}` : '不限次数', false, 'folder')}
        ${statCard('今日下载次数', fmtCount(used.download_count), limits.download_count ? `上限 ${fmtCount(limits.download_count)}` : '不限次数', false, 'list')}
      </div>

      <div class="grid-3">
        <div class="card mini-stat"><div class="card-body">
          <div class="stat-label">${icon('folder')} 归我负责的文件</div>
          <div class="stat-value">${Number(held.count || 0).toLocaleString('zh-CN')}</div>
          <div class="stat-sub">占用 ${fmtBytes(held.size)}</div>
        </div></div>
        ${scopeCard}
        <div class="card mini-stat"><div class="card-body">
          <div class="stat-label">${icon('download')} 分享被领取</div>
          <div class="stat-value">${Number(held.downloads || 0).toLocaleString('zh-CN')}</div>
          <div class="stat-sub">我的分享累计</div>
        </div></div>
      </div>

      <div class="grid-2">
        <div class="card">
          <div class="card-head"><div><h2>${personalAdmin ? '今日用量' : '今日额度'}</h2><p>${personalAdmin ? '管理员账号不设配额上限，以下为本人实际用量' : '0 表示管理员未设置上限；仅统计当前账号'}</p></div></div>
          <div class="card-body">
            ${quotaBar('上传流量', used.upload_bytes, limits.upload_bytes)}
            ${quotaBar('下载流量', used.download_bytes, limits.download_bytes)}
            ${quotaBar('上传次数', used.upload_count, limits.upload_count, fmtCount)}
            ${quotaBar('下载次数', used.download_count, limits.download_count, fmtCount)}
            <p class="field-hint" style="margin:14px 0 8px">累计限制（不受每日重置影响）</p>
            ${quotaBar('累计下载流量', lifetime.download_bytes, lifetime.download_limit)}
            ${quotaBar('当前存储占用', lifetime.storage_used ?? held.size, lifetime.storage_limit)}
          </div>
        </div>
        ${sideCard}
      </div>

      <div class="grid-2">
        <div class="card">
          <div class="card-head"><div><h2>最近上传</h2></div><button class="btn btn-sm btn-ghost" type="button" data-nav="user/records">${icon('arrowRight')}全部</button></div>
          <div class="table-wrap"><table><thead><tr><th>时间</th><th>文件</th><th>大小</th><th>IP / 归属地</th></tr></thead>
          <tbody>${(data.recent_uploads || []).map((row) => `<tr>
            <td class="cell-sub nowrap">${fmtDateTime(row.created_at)}</td>
            <td class="col-truncate">${fileCell(row.file_name || '—', row.file_code || '', { compact: true })}</td>
            <td class="nowrap">${row.file_size ? fmtBytes(row.file_size) : '—'}</td>
            <td class="nowrap">${ipRegionCell(row.ip, row.region)}</td>
          </tr>`).join('') || `<tr><td colspan="4">${emptyBlock('暂无上传记录')}</td></tr>`}</tbody></table></div>
        </div>
        <div class="card">
          <div class="card-head"><div><h2>最近下载</h2></div><button class="btn btn-sm btn-ghost" type="button" data-nav="user/records">${icon('arrowRight')}全部</button></div>
          <div class="table-wrap"><table><thead><tr><th>时间</th><th>文件</th><th>大小</th><th>IP / 归属地</th></tr></thead>
          <tbody>${(data.recent_downloads || []).map((row) => `<tr>
            <td class="cell-sub nowrap">${fmtDateTime(row.created_at)}</td>
            <td class="col-truncate">${fileCell(row.file_name || '—', row.file_code || '', { compact: true })}</td>
            <td class="nowrap">${row.file_size ? fmtBytes(row.file_size) : '—'}</td>
            <td class="nowrap">${ipRegionCell(row.ip, row.region)}</td>
          </tr>`).join('') || `<tr><td colspan="4">${emptyBlock('暂无下载记录')}</td></tr>`}</tbody></table></div>
        </div>
      </div>
    </div>`;
}

const EXPIRE_LABELS = {
  day: '天',
  hour: '小时',
  minute: '分钟',
  count: '次取件',
};

function expiryFields(config, idPrefix = 'share-expire') {
  const styles = Array.isArray(config.expire_style) && config.expire_style.length
    ? config.expire_style.filter((style) => style !== 'forever')
    : ['day', 'hour', 'minute', 'count'];
  const defaultStyle = styles.includes(config.default_expire_style) ? config.default_expire_style : styles[0];
  const requestedDefault = Math.floor(Number(config.default_expire_value));
  const defaultValue = Number.isFinite(requestedDefault) && requestedDefault >= 1 ? requestedDefault : 1;
  const options = styles.map((style) => `<option value="${e(style)}" ${style === defaultStyle ? 'selected' : ''}>${e(EXPIRE_LABELS[style] || style)}</option>`).join('');
  const maxHint = Number(config.max_save_seconds) > 0
    ? `最长保存 ${fmtDuration(config.max_save_seconds)}（管理员限制）`
    : '最长保存 7 天';
  const maxCount = Number(config.max_expire_count) || 100;
  const defaultLimit = Number(config.default_download_limit) || 20;
  const countHint = `限时方式默认最多 ${defaultLimit} 次取件，次数方式最多 ${maxCount} 次，不允许永久`;
  return `
    <div class="form-grid">
      <div class="field">
        <label for="${e(idPrefix)}-style">有效期类型</label>
        <select class="select" id="${e(idPrefix)}-style" name="expire_style">${options}</select>
      </div>
      <div class="field">
        <label for="${e(idPrefix)}-value">有效期数值</label>
        <input class="input" id="${e(idPrefix)}-value" name="expire_value" type="number" min="1" value="${defaultValue}" data-count-max="${maxCount}">
        <p class="field-hint">${e(maxHint)} · ${e(countHint)}</p>
      </div>
    </div>`;
}

const SHA256_K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

function rotr32(value, bits) {
  return ((value >>> bits) | (value << (32 - bits))) >>> 0;
}

/* 增量 SHA-256：支持在不加载整个文件的情况下计算分片上传所需的 file_hash，
 * 也不依赖仅安全上下文可用的 crypto.subtle。 */
function createSha256() {
  const h = new Uint32Array([
    0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a,
    0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
  ]);
  const block = new Uint8Array(64);
  const w = new Uint32Array(64);
  let blockLen = 0;
  let totalBytes = 0;

  function compress() {
    for (let i = 0; i < 16; i += 1) {
      w[i] = (
        (block[i * 4] << 24)
        | (block[i * 4 + 1] << 16)
        | (block[i * 4 + 2] << 8)
        | block[i * 4 + 3]
      ) >>> 0;
    }
    for (let i = 16; i < 64; i += 1) {
      const x = w[i - 15];
      const y = w[i - 2];
      const s0 = (rotr32(x, 7) ^ rotr32(x, 18) ^ (x >>> 3)) >>> 0;
      const s1 = (rotr32(y, 17) ^ rotr32(y, 19) ^ (y >>> 10)) >>> 0;
      w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
    }
    let a = h[0];
    let b = h[1];
    let c = h[2];
    let d = h[3];
    let e = h[4];
    let f = h[5];
    let g = h[6];
    let hh = h[7];
    for (let i = 0; i < 64; i += 1) {
      const s1 = (rotr32(e, 6) ^ rotr32(e, 11) ^ rotr32(e, 25)) >>> 0;
      const ch = ((e & f) ^ ((~e) & g)) >>> 0;
      const temp1 = (hh + s1 + ch + SHA256_K[i] + w[i]) >>> 0;
      const s0 = (rotr32(a, 2) ^ rotr32(a, 13) ^ rotr32(a, 22)) >>> 0;
      const maj = ((a & b) ^ (a & c) ^ (b & c)) >>> 0;
      const temp2 = (s0 + maj) >>> 0;
      hh = g;
      g = f;
      f = e;
      e = (d + temp1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (temp1 + temp2) >>> 0;
    }
    h[0] = (h[0] + a) >>> 0;
    h[1] = (h[1] + b) >>> 0;
    h[2] = (h[2] + c) >>> 0;
    h[3] = (h[3] + d) >>> 0;
    h[4] = (h[4] + e) >>> 0;
    h[5] = (h[5] + f) >>> 0;
    h[6] = (h[6] + g) >>> 0;
    h[7] = (h[7] + hh) >>> 0;
  }

  function update(data) {
    let offset = 0;
    totalBytes += data.length;
    if (blockLen > 0) {
      const take = Math.min(64 - blockLen, data.length);
      block.set(data.subarray(0, take), blockLen);
      blockLen += take;
      offset += take;
      if (blockLen === 64) {
        compress();
        blockLen = 0;
      }
    }
    while (offset + 64 <= data.length) {
      block.set(data.subarray(offset, offset + 64));
      compress();
      offset += 64;
    }
    if (offset < data.length) {
      block.set(data.subarray(offset), 0);
      blockLen = data.length - offset;
    }
  }

  function digestHex() {
    const bitsHigh = Math.floor(totalBytes / 0x20000000) >>> 0;
    const bitsLow = (totalBytes * 8) % 0x100000000;
    block[blockLen] = 0x80;
    blockLen += 1;
    if (blockLen > 56) {
      block.fill(0, blockLen, 64);
      compress();
      blockLen = 0;
    }
    block.fill(0, blockLen, 56);
    block[56] = (bitsHigh >>> 24) & 0xff;
    block[57] = (bitsHigh >>> 16) & 0xff;
    block[58] = (bitsHigh >>> 8) & 0xff;
    block[59] = bitsHigh & 0xff;
    block[60] = (bitsLow >>> 24) & 0xff;
    block[61] = (bitsLow >>> 16) & 0xff;
    block[62] = (bitsLow >>> 8) & 0xff;
    block[63] = bitsLow & 0xff;
    compress();
    return Array.from(h)
      .map((value) => (value >>> 0).toString(16).padStart(8, '0'))
      .join('');
  }

  return { update, digestHex };
}

function abortError() {
  const error = new Error('上传已取消');
  error.name = 'AbortError';
  return error;
}

async function sha256File(file, task) {
  const hasher = createSha256();
  const sliceSize = 1024 * 1024;
  const total = Math.max(1, file.size);
  for (let offset = 0; offset < file.size; offset += sliceSize) {
    if (task && (task.cancelled || state.uploadTask !== task)) throw abortError();
    const buffer = await file.slice(offset, Math.min(file.size, offset + sliceSize)).arrayBuffer();
    hasher.update(new Uint8Array(buffer));
    if (task) {
      const percent = Math.min(100, Math.round((Math.min(file.size, offset + sliceSize) / total) * 100));
      updateChunkProgressUI(task, `正在计算文件校验值 ${percent}%`, {
        percent,
        showCancel: true,
        showResume: false,
      });
    }
  }
  return hasher.digestHex();
}

async function chunkApiRequest(task, path, options = {}, abortable = true) {
  if (!abortable) return api(path, options);
  const controller = new AbortController();
  task.abortController = controller;
  try {
    return await api(path, { ...options, signal: controller.signal });
  } finally {
    if (task.abortController === controller) task.abortController = null;
  }
}

function discardChunkSession(task, uploadId) {
  if (!uploadId) return Promise.resolve(true);
  if (!task.discardPromise) {
    const promise = api(`/chunk/upload/${encodeURIComponent(uploadId)}`, {
      method: 'DELETE',
    })
      .then(() => true)
      .catch((error) => {
        if (error && error.status === 404) return true;
        task.discardError = errorMessage(error);
        return false;
      })
      .finally(() => {
        if (task.discardPromise === promise) task.discardPromise = null;
      });
    task.discardPromise = promise;
  }
  return task.discardPromise;
}

function getChunkPanelNodes() {
  return {
    panel: document.getElementById('chunk-upload-panel'),
    status: document.getElementById('chunk-upload-status'),
    percent: document.getElementById('chunk-upload-percent'),
    progressWrap: document.getElementById('chunk-progress-wrap'),
    bar: document.getElementById('chunk-upload-bar'),
    resume: document.getElementById('chunk-resume-btn'),
    cancel: document.getElementById('chunk-cancel-btn'),
    error: document.getElementById('chunk-upload-error'),
  };
}

function clearChunkPanel() {
  const nodes = getChunkPanelNodes();
  if (!nodes.panel) return;
  nodes.panel.hidden = true;
  if (nodes.error) nodes.error.hidden = true;
  if (nodes.resume) nodes.resume.hidden = true;
  if (nodes.cancel) nodes.cancel.hidden = true;
}

function updateChunkProgressUI(task, statusText = '', options = {}) {
  const nodes = getChunkPanelNodes();
  if (!nodes.panel) return;
  const total = Math.max(
    1,
    Number(task.totalChunks || Math.ceil(task.file.size / Math.max(1, task.chunkSize)) || 1),
  );
  const uploaded = task.uploaded ? task.uploaded.size : 0;
  const percent = options.percent !== undefined
    ? Math.max(0, Math.min(100, Number(options.percent) || 0))
    : Math.max(0, Math.min(100, Math.round((uploaded / total) * 100)));
  nodes.panel.hidden = false;
  nodes.bar.style.width = `${percent}%`;
  nodes.percent.textContent = `${percent}%`;
  const paused = !!options.paused;
  nodes.progressWrap.classList.toggle('warn', paused);
  let label = statusText;
  if (!label) {
    label = paused
      ? `上传中断，已上传 ${uploaded}/${total} 片`
      : `正在上传分片 ${uploaded}/${total}`;
  }
  nodes.status.textContent = label;
  nodes.resume.hidden = !options.showResume;
  nodes.resume.disabled = !!task.running;
  nodes.cancel.hidden = !(options.showCancel !== undefined ? options.showCancel : true);
  nodes.cancel.disabled = false;
  nodes.error.hidden = !options.error;
  nodes.error.textContent = options.error || '';
}

function syncChunkPanel() {
  const task = state.uploadTask;
  if (!task) {
    clearChunkPanel();
    return;
  }
  if (task.running) {
    updateChunkProgressUI(task, task.uploadId ? '' : '正在处理上传...', {
      showCancel: true,
      showResume: false,
    });
  } else if (task.cancelled) {
    updateChunkProgressUI(task, '取消上传失败，请重试', {
      showCancel: true,
      showResume: false,
      paused: true,
      error: task.error,
    });
  } else {
    updateChunkProgressUI(task, '', {
      showCancel: true,
      showResume: true,
      paused: true,
      error: task.error,
    });
  }
}

async function runChunkTask(task) {
  if (task.running || task.cancelled) return;
  task.running = true;
  task.error = '';
  updateChunkProgressUI(task, task.uploadId ? '正在恢复上传...' : '正在初始化上传...', {
    showCancel: true,
    showResume: false,
    paused: false,
  });
  try {
    if (task.uploadId) {
      try {
        const status = await chunkApiRequest(task, `/chunk/upload/status/${encodeURIComponent(task.uploadId)}`, {}, false);
        if (task.cancelled || state.uploadTask !== task) throw abortError();
        if (status.completed && status.share_code) {
          // 合并已完成但上次响应丢失：直接展示同一分享，不再重传或重复建分享。
          if (state.uploadTask === task) state.uploadTask = null;
          task.running = false;
          clearChunkPanel();
          showShareResult(status.share_code, status.share_name || task.file.name);
          return;
        }
        task.totalChunks = Number(status.total_chunks || task.totalChunks);
        task.chunkSize = Number(status.chunk_size || task.chunkSize);
        if (status.completed) {
          task.uploaded = new Set(
            Array.from({ length: task.totalChunks }, (_, index) => index),
          );
        } else {
          task.uploaded = new Set((status.uploaded_chunks || []).map(Number));
        }
      } catch (error) {
        if (error.status === 404) {
          task.uploadId = null;
          task.uploaded = new Set();
        } else {
          throw error;
        }
      }
    }
    if (task.cancelled || state.uploadTask !== task) throw abortError();
    if (!task.uploadId) {
      // 初始化请求不随取消中断：拿到 upload_id 后立即清理服务端会话。
      const init = await chunkApiRequest(task, '/chunk/upload/init/', {
        method: 'POST',
        body: {
          file_name: task.file.name,
          file_size: task.file.size,
          chunk_size: task.chunkSize,
          file_hash: task.fileHash,
        },
      }, false);
      task.uploadId = init.upload_id;
      task.chunkSize = Number(init.chunk_size || task.chunkSize);
      task.totalChunks = Number(
        init.total_chunks || Math.max(1, Math.ceil(task.file.size / task.chunkSize)),
      );
      task.uploaded = new Set((init.uploaded_chunks || []).map(Number));
      if (task.cancelled || state.uploadTask !== task) throw abortError();
    }
    updateChunkProgressUI(task, '', { showCancel: true, showResume: false });
    for (let index = 0; index < task.totalChunks; index += 1) {
      if (task.cancelled || state.uploadTask !== task) throw abortError();
      if (task.uploaded.has(index)) continue;
      const start = index * task.chunkSize;
      const end = Math.min(task.file.size, start + task.chunkSize);
      const payload = new FormData();
      payload.append('chunk', task.file.slice(start, end), `chunk_${index}`);
      await chunkApiRequest(task, `/chunk/upload/chunk/${encodeURIComponent(task.uploadId)}/${index}`, {
        method: 'POST',
        body: payload,
      });
      if (task.cancelled || state.uploadTask !== task) throw abortError();
      task.uploaded.add(index);
      updateChunkProgressUI(task, '', { showCancel: true, showResume: false });
    }
    if (task.cancelled || state.uploadTask !== task) throw abortError();
    updateChunkProgressUI(task, '正在合并分片...', {
      showCancel: true,
      showResume: false,
      percent: 100,
    });
    const result = await chunkApiRequest(task, `/chunk/upload/complete/${encodeURIComponent(task.uploadId)}`, {
      method: 'POST',
      body: { expire_value: task.expireValue, expire_style: task.expireStyle },
    });
    if (task.cancelled || state.uploadTask !== task) throw abortError();
    if (state.uploadTask === task) state.uploadTask = null;
    task.running = false;
    clearChunkPanel();
    showShareResult(result.code, result.name || task.file.name);
  } catch (error) {
    task.abortController = null;
    task.running = false;
    if (task.cancelled) {
      return;
    }
    if ((error && error.name === 'AbortError') || state.uploadTask !== task) {
      return;
    }
    if (task.uploadId) {
      task.error = errorMessage(error);
      updateChunkProgressUI(task, '', {
        showCancel: true,
        showResume: true,
        paused: true,
        error: task.error,
      });
      return;
    }
    if (error && error.code === 'NETWORK') {
      // 初始化阶段的网络中断也保留任务，继续上传时会用同一内容哈希重新初始化。
      task.error = errorMessage(error);
      updateChunkProgressUI(task, '上传中断，可点击“继续上传”重试', {
        showCancel: true,
        showResume: true,
        paused: true,
        error: task.error,
      });
      return;
    }
    state.uploadTask = null;
    clearChunkPanel();
    throw error;
  }
}

function startChunkTask(task) {
  const promise = runChunkTask(task);
  task.runPromise = promise;
  promise.catch(() => {}).finally(() => {
    if (task.runPromise === promise) task.runPromise = null;
  });
  return promise;
}

async function uploadChunkedFile(form) {
  const fileInput = form.querySelector('input[type="file"]');
  const file = fileInput && fileInput.files && fileInput.files[0];
  if (!file) throw new Error('请选择文件');
  const data = new FormData(form);
  const shareConfig = state.shareConfig || {};
  const fallbackStyle = shareConfig.default_expire_style || 'day';
  const fallbackValue = Number(shareConfig.default_expire_value) >= 1 ? Number(shareConfig.default_expire_value) : 1;
  const expireStyle = String(data.get('expire_style') || fallbackStyle);
  let expireValue = Number(data.get('expire_value') || fallbackValue);
  if (!Number.isFinite(expireValue) || expireValue < 1) {
    expireValue = fallbackValue;
  }
  const chunkSize = 5 * 1024 * 1024;
  const task = {
    file,
    fileHash: null,
    chunkSize,
    uploadId: null,
    totalChunks: Math.max(1, Math.ceil(file.size / chunkSize)),
    uploaded: new Set(),
    expireStyle,
    expireValue,
    abortController: null,
    cancelled: false,
    running: false,
    error: '',
  };
  state.uploadTask = task;
  try {
    task.running = true;
    updateChunkProgressUI(task, '正在计算文件校验值...', {
      percent: 0,
      showCancel: true,
      showResume: false,
    });
    task.fileHash = await sha256File(file, task);
  } catch (error) {
    task.running = false;
    if (task.cancelled || (error && error.name === 'AbortError')) return;
    state.uploadTask = null;
    clearChunkPanel();
    throw error;
  }
  task.running = false;
  if (task.cancelled || state.uploadTask !== task) return;
  await startChunkTask(task);
}

async function resumeChunkUpload() {
  const task = state.uploadTask;
  if (!task || task.running) return;
  if (!task.fileHash) {
    task.running = true;
    try {
      task.fileHash = await sha256File(task.file, task);
    } catch (error) {
      task.running = false;
      if (task.cancelled || (error && error.name === 'AbortError')) return;
      throw error;
    }
    task.running = false;
  }
  await startChunkTask(task);
}

async function cancelChunkUpload() {
  const task = state.uploadTask;
  if (!task) return;
  task.cancelled = true;
  task.error = '';
  if (task.abortController) {
    try {
      task.abortController.abort();
    } catch (error) { /* 忽略 */ }
  }
  // 初始化请求不可中断：等它返回 upload_id 后再补发 DELETE 清理服务端会话。
  if (task.runPromise) {
    try {
      await task.runPromise;
    } catch (error) { /* 结果由取消流程统一处理 */ }
  }
  const uploadId = task.uploadId;
  if (uploadId) {
    updateChunkProgressUI(task, '正在取消上传...', {
      showCancel: false,
      showResume: false,
      paused: true,
    });
    const cleaned = await discardChunkSession(task, uploadId);
    if (!cleaned) {
      task.running = false;
      task.error = `取消上传时清理会话失败：${task.discardError || '未知错误'}`;
      if (state.uploadTask === task) {
        updateChunkProgressUI(task, '取消上传失败，请重试', {
          showCancel: true,
          showResume: false,
          paused: true,
          error: task.error,
        });
      }
      toast(task.error, 'error');
      return;
    }
  }
  if (state.uploadTask === task) state.uploadTask = null;
  task.running = false;
  clearChunkPanel();
  toast('已取消上传');
}

function userUploadHtml(config) {
  const tab = state.uploadTab === 'text' ? 'text' : 'file';
  const maxBytes = Number(config.upload_size || 0);
  const maxSize = fmtBytes(maxBytes);
  const textLimit = maxBytes > 0 ? `maxlength="${maxBytes}"` : '';
  const textHint = maxBytes > 0 ? `最多 ${maxSize}（按 UTF-8 字节计）` : '按全局单文件上限计';
  const chunkEnabled = Number(config.enable_chunk) === 1;
  return `
    <div class="card upload-card">
      <div class="card-head"><div><h2>上传分享</h2><p>登录状态下上传会自动归属到你的账号，并计入每日额度</p></div>
        <span class="badge">单文件上限 ${e(maxSize)}</span></div>
      <div class="card-body">
        <div class="segmented" role="tablist" aria-label="上传类型">
          <button class="btn btn-sm ${tab === 'file' ? 'btn-primary' : ''}" type="button" role="tab" aria-selected="${tab === 'file'}" data-action="upload-tab" data-tab="file">${icon('upload')}文件</button>
          <button class="btn btn-sm ${tab === 'text' ? 'btn-primary' : ''}" type="button" role="tab" aria-selected="${tab === 'text'}" data-action="upload-tab" data-tab="text">${icon('edit')}文本</button>
        </div>
        ${tab === 'file' ? `
        <form data-form="upload-file" enctype="multipart/form-data" class="upload-form">
          <div class="upload-drop">
            <span class="upload-drop-icon" aria-hidden="true">${icon('upload', 24)}</span>
            <div class="upload-drop-copy">
              <label for="upload-file-input">选择要分享的文件</label>
              <p class="field-hint">${chunkEnabled ? '已启用分片上传：支持进度显示、取消与网络中断后续传。' : '上传后会生成提取码，对方在站点首页输入即可取件。'}</p>
            </div>
            <input class="input file-input" id="upload-file-input" name="file" type="file" required aria-label="选择文件">
          </div>
          ${chunkEnabled ? `<p class="field-hint upload-chunk-hint">文件会按 5 MB 分片上传；大文件失败后可在下方面板继续上传。</p>` : ''}
          <div class="upload-options">
            ${expiryFields(config)}
            <button class="btn btn-primary" type="submit">${icon('upload')}上传文件</button>
          </div>
          ${chunkEnabled ? `
          <div class="upload-progress" id="chunk-upload-panel" hidden>
            <div class="quota-top"><span id="chunk-upload-status">准备上传...</span><span id="chunk-upload-percent">0%</span></div>
            <div class="progress" id="chunk-progress-wrap"><span id="chunk-upload-bar" style="width:0%"></span></div>
            <div class="toolbar" style="margin-top:10px">
              <button class="btn btn-sm" type="button" id="chunk-resume-btn" data-action="resume-chunk-upload" hidden>继续上传</button>
              <button class="btn btn-sm btn-danger" type="button" id="chunk-cancel-btn" data-action="cancel-chunk-upload" hidden>取消上传</button>
            </div>
            <div class="inline-note" id="chunk-upload-error" hidden></div>
          </div>` : ''}
        </form>` : `
        <form data-form="upload-text" class="upload-form">
          <div class="field">
            <label for="upload-text-input">文本内容</label>
            <textarea class="textarea" id="upload-text-input" name="text" rows="9" ${textLimit} required placeholder="粘贴要分享的文本，${e(textHint)}"></textarea>
            <p class="field-hint">${e(textHint)}；适合分享代码片段、链接或短消息。</p>
          </div>
          <div class="upload-options">
            ${expiryFields(config)}
            <button class="btn btn-primary" type="submit">${icon('upload')}创建文本分享</button>
          </div>
        </form>`}
        <div class="inline-note upload-note">
          ${icon('link')} 上传成功后会生成提取码与分享地址。你可以只发送提取码，对方在首页输入即可取件。
        </div>
      </div>
    </div>`;
}

function showShareResult(code, name, options = {}) {
  const shareUrl = `${location.origin}/#/?code=${encodeURIComponent(code)}`;
  const title = options.title || '上传成功';
  const hint = options.hint || '';
  openModal({
    title,
    body: `<div class="stack">
      <div><div class="cell-sub">文件 / 内容</div><div class="cell-main">${e(name || 'Text')}</div></div>
      <div class="share-code-box"><div class="cell-sub">提取码</div><div class="share-code mono">${e(code)}</div></div>
      <div><div class="cell-sub">分享地址</div><div class="mono share-url">${e(shareUrl)}</div></div>
      ${hint ? `<div class="inline-note">${e(hint)}</div>` : ''}
    </div>`,
    footer: `<button class="btn" type="button" data-action="copy" data-value="${e(shareUrl)}">${icon('copy')}复制链接</button><button class="btn btn-primary" type="button" data-action="copy" data-value="${e(code)}">${icon('copy')}复制提取码</button><button class="btn" type="button" data-close-modal>完成</button>`,
  });
}

function userFilesHtml(data) {
  const list = listState('user/files', {});
  const me = state.me || {};
  const personalAdmin = !!(me.is_admin && Number((me.user || {}).id) === 0);
  return `
    <div class="card">
      <div class="card-head"><div><h2>我的文件</h2><p>${data.total || 0} 个分享 · ${personalAdmin ? '管理员 · 用户界面，仅显示归你本人负责的文件' : '仅显示归你本人负责的文件，其他用户无法查看或操作'}</p></div><button class="btn btn-sm" type="button" data-action="reload">${icon('refresh')}刷新</button></div>
      <div class="card-body" style="padding-bottom:0">
        <form class="toolbar" data-filter="user/files">
          <input class="input" name="keyword" value="${e(list.keyword || '')}" placeholder="搜索文件名 / 口令" aria-label="搜索文件名或口令">
          <select class="select" name="status" aria-label="按状态筛选">
            <option value="" ${!list.status ? 'selected' : ''}>全部状态</option>
            <option value="active" ${list.status === 'active' ? 'selected' : ''}>有效</option>
            <option value="expired" ${list.status === 'expired' ? 'selected' : ''}>已过期</option>
          </select>
          <button class="btn" type="submit">${icon('search')}筛选</button>
        </form>
      </div>
      <div class="table-wrap"><table>
        <thead><tr><th>文件 / 文本</th><th>口令</th><th>大小</th><th>状态</th><th>到期</th><th>剩余取件</th><th>创建时间</th><th></th></tr></thead>
        <tbody>${(data.data || []).map((row) => `<tr>
          <td class="col-truncate">${stackCell(row.name, `${row.is_text ? '文本' : '文件'}${row.is_chunked ? ' · 分片' : ''} · 归属：${personalAdmin ? '管理员本人' : '我'}`, 'cell-sub')}</td>
          <td class="nowrap"><span class="badge mono">${e(row.code)}</span></td>
          <td class="nowrap">${fmtBytes(row.size)}</td>
          <td class="nowrap">${row.is_expired ? badge('已过期', 'warning') : badge('有效', 'success')}</td>
          <td class="cell-sub nowrap">${row.expired_at ? fmtDateTime(row.expired_at) : '—'}</td>
          <td class="nowrap"><span class="badge">${Number(row.remaining_downloads ?? row.expired_count ?? 0)} 次</span><div class="cell-sub">已用 ${Number(row.used_count || 0)}</div></td>
          <td class="cell-sub nowrap">${fmtDateTime(row.created_at)}</td>
          <td class="actions-cell"><div class="actions">
            ${!row.is_expired ? `<button class="btn btn-sm" type="button" data-action="copy" data-value="${e(`${location.origin}/#/?code=${encodeURIComponent(row.code)}`)}" title="复制分享链接">${icon('link')}链接</button>` : ''}
            <button class="btn btn-sm" type="button" data-action="copy" data-value="${e(row.code)}">${icon('copy')}口令</button>
            <button class="btn btn-sm" type="button" data-action="rename-my-file" data-id="${row.id}" data-name="${e(row.name)}" title="修改显示名称">${icon('edit')}重命名</button>
            ${row.can_renew ? `<button class="btn btn-sm" type="button" data-action="renew-my-file" data-id="${row.id}" data-name="${e(row.name)}" data-default-days="${Number(row.renew_default_days || 7)}" data-max="${e(row.max_expire_at || '')}" title="续期天数不能超过存储时间硬上限">${icon('clock')}续期</button>` : ''}
            <button class="btn btn-sm btn-danger" type="button" data-action="delete-my-file" data-id="${row.id}" data-name="${e(row.name)}" aria-label="删除 ${e(row.name)}" title="删除分享">${icon('trash')}</button>
          </div></td>
        </tr>`).join('') || `<tr><td colspan="8">${emptyBlock('还没有上传文件', '登录状态下在首页上传即可在这里看到')}</td></tr>`}</tbody>
      </table></div>
      ${pager(data, 'user/files')}
    </div>`;
}

function userRecordsHtml(data) {
  return `
    <div class="card">
      <div class="card-head"><div><h2>操作日志</h2><p>仅显示当前账号自己的操作记录，不包含其他用户或系统日志 · 保留最近 ${Number((state.config && state.config.auth && state.config.auth.log_retention_days) || 90)} 天</p></div>
        <button class="btn btn-sm" type="button" data-action="reload">${icon('refresh')}刷新</button></div>
      <div class="table-wrap"><table>
        <thead><tr><th>时间</th><th>类型</th><th>文件</th><th>大小</th><th>IP / 归属地</th><th>状态</th></tr></thead>
        <tbody>${(data.data || []).map((row) => `<tr>
          <td class="cell-sub nowrap">${fmtDateTime(row.created_at)}</td>
          <td class="nowrap">${kindBadge(row.kind)}</td>
          <td class="col-truncate">${fileCell(row.file_name || row.detail || '—', row.file_code || '')}</td>
          <td class="nowrap">${row.file_size ? fmtBytes(row.file_size) : '—'}</td>
          <td class="nowrap">${ipRegionCell(row.ip, row.region)}</td>
          <td class="nowrap">${row.status === 'ok' ? badge('成功', 'success') : badge('失败', 'danger')}</td>
        </tr>`).join('') || `<tr><td colspan="6">${emptyBlock('暂无操作记录')}</td></tr>`}</tbody>
      </table></div>
      ${pager(data, 'user/records')}
    </div>`;
}

function userProfileHtml(oauthData, overviewData = {}) {
  const user = (state.me && state.me.user) || {};
  const isRootAdmin = Number(user.id) === 0;
  const providers = (state.config && state.config.oauth_providers) || [];
  const bound = (oauthData && oauthData.data) || [];
  const providerEntries = providers.map((provider) => ({
    provider,
    item: bound.find((entry) => entry.provider_id === provider.id || entry.provider_slug === provider.slug),
  }));
  const boundCount = providerEntries.filter((entry) => entry.item).length;
  const providerMark = (name) => Array.from(String(name || '').trim())[0] || '?';
  const account = overviewData.user || user;
  const roleTag = user.role === 'admin' ? `<span class="badge accent">管理员</span>` : `<span class="badge">普通用户</span>`;
  const sessionLabel = '用户界面';
  return `
    <div class="stack profile-page">
      <section class="card profile-hero">
        <div class="card-body profile-hero-body">
          <div class="profile-hero-avatar">${avatarMark({ ...user, avatar: account.avatar ?? user.avatar }, 68)}</div>
          <div class="profile-hero-copy">
            <div class="profile-hero-name">
              <h2>${e(user.username || '未登录')}</h2>
              ${roleTag}
              ${isRootAdmin ? '<span class="tag">内置管理员</span>' : ''}
            </div>
            <p>${e(user.email || '未设置邮箱')} · ${e(sessionLabel)}</p>
            <div class="tag-row">
              <span class="tag">${icon('clock', 12)}最近登录 ${user.last_login_at ? e(fmtDateTime(user.last_login_at)) : '—'}</span>
              <span class="tag">${isRootAdmin ? '账号永久绑定管理员' : '账号永久有效'}</span>
              <span class="tag">${isRootAdmin ? '改密 / 改名会轮换全部管理端会话' : '支持第三方登录绑定'}</span>
            </div>
          </div>
        </div>
      </section>

      <div class="profile-grid">
        <section class="card profile-card">
          <div class="card-head"><div><h2>账号资料</h2><p>${isRootAdmin ? '管理员账号始终绑定内置管理员身份' : '用户名与邮箱由管理员维护'}</p></div><span class="tag">基本资料</span></div>
          <div class="card-body">
            <dl class="kv profile-kv">
              <dt>用户名</dt><dd>${e(user.username || '—')}</dd>
              <dt>邮箱</dt><dd>${e(user.email || '未设置')}</dd>
              <dt>角色</dt><dd>${roleTag}</dd>
              <dt>账号有效期</dt><dd>永久有效</dd>
              <dt>注册时间</dt><dd>${fmtDateTime(user.created_at)}</dd>
              <dt>最近登录</dt><dd>${user.last_login_at ? `${fmtDateTime(user.last_login_at)} · ${e(user.last_login_ip || '')}` : '—'}</dd>
            </dl>
            <div class="avatar-editor">
              <div class="avatar-editor-preview">${avatarMark({ ...user, avatar: account.avatar ?? user.avatar }, 64)}</div>
              <form data-form="avatar" class="avatar-form">
                <div class="field">
                  <label for="avatar-value">个人头像</label>
                  <input class="input" id="avatar-value" name="avatar" value="${e(user.avatar || '')}" placeholder="WeAvatar 邮箱 / 哈希 或图片 URL" autocomplete="off">
                  <p class="field-hint">留空显示用户名首字母；填写邮箱或哈希时使用 weavatar.com，也可填写 http(s) 图片地址</p>
                </div>
                <button class="btn btn-primary btn-sm" type="submit">保存头像</button>
              </form>
            </div>
            ${isRootAdmin ? `
            <div class="settings-subsection">
              <h3>管理员账号名</h3>
              <p class="field-hint">修改后所有会话立即失效，需要用新账号重新登录；管理员身份始终绑定内置账户。</p>
              <form data-form="admin-username" class="compact-form">
                <div class="form-grid">
                  <div class="field"><label for="profile-admin-username">管理员账号</label><input class="input" id="profile-admin-username" name="username" value="${e(user.username || '')}" maxlength="32" required autocomplete="username"></div>
                  <div class="field"><label for="profile-admin-username-pw">当前密码</label><input class="input" id="profile-admin-username-pw" name="current_password" type="password" autocomplete="current-password" required></div>
                </div>
                <button class="btn btn-primary btn-sm" type="submit">更新管理员账号</button>
              </form>
            </div>` : `
            <div class="settings-subsection">
              <h3>账号有效期</h3>
              <p class="field-hint">账号永久有效，不会到期；上传的文件与文本分享仍须设置有效期与取件次数，到期后自动清理。</p>
            </div>`}
          </div>
        </section>

        <section class="card profile-card">
          <div class="card-head"><div><h2>密码安全</h2><p>修改后其他设备需要重新登录</p></div><span class="tag">登录凭证</span></div>
          <div class="card-body">
            <form data-form="password">
              <div class="field"><label for="pwd-current">当前密码</label><input class="input" id="pwd-current" name="current_password" type="password" ${user.has_password === false ? '' : 'required'} autocomplete="current-password"><p class="field-hint">${user.has_password === false ? '当前账号通过 OAuth 登录，可直接设置密码' : ''}</p></div>
              <div class="field"><label for="pwd-new">新密码</label><input class="input" id="pwd-new" name="new_password" type="password" autocomplete="new-password" required><p class="field-hint">至少 ${Number((state.config && state.config.auth && state.config.auth.password_min_length) || 8)} 位，不能包含空格或其他空白字符</p></div>
              <div class="field"><label for="pwd-confirm">确认新密码</label><input class="input" id="pwd-confirm" name="confirm" type="password" autocomplete="new-password" required></div>
              <button class="btn btn-primary" type="submit">保存新密码</button>
            </form>
            ${isRootAdmin ? `<div class="inline-note profile-inline-note">${icon('shield', 14)} 管理员账号同时拥有用户界面与管理权限；修改密码会立即让全部管理端会话失效。</div>` : ''}
            ${!isRootAdmin && user.email && state.config && state.config.auth && state.config.auth.smtp_verified ? `<div class="auth-links" style="justify-content:flex-start"><a href="#/forgot">忘记当前密码？通过邮箱验证码重置</a></div>` : ''}
          </div>
        </section>

        <section class="card profile-card">
          <div class="card-head"><div><h2>第三方绑定</h2><p>绑定后可使用 OAuth2.0 账号直接登录</p></div><span class="tag">${providers.length ? `已绑定 ${boundCount} / ${providers.length}` : '未配置服务商'}</span></div>
          <div class="card-body">
            ${providers.length ? `<div class="binding-list">${providerEntries.map(({ provider, item }) => `
              <div class="binding-item${item ? ' is-bound' : ''}">
                <span class="binding-mark" aria-hidden="true">${e(providerMark(provider.name))}</span>
                <div class="binding-copy">
                  <div class="binding-title"><strong>${e(provider.name)}</strong>${item ? badge('已绑定', 'success') : badge('未绑定', '')}</div>
                  <span class="binding-meta">${item
                    ? (item.email ? `${icon('mail', 13)}<span title="${e(item.email)}">${e(item.email)}</span>` : '已连接该服务商账号，可用于快捷登录')
                    : '尚未绑定，绑定后可使用该服务商账号快捷登录'}</span>
                </div>
                ${item
                  ? `<button class="btn btn-sm binding-btn binding-unbind" type="button" data-action="unbind-oauth" data-provider="${item.provider_id}">解绑</button>`
                  : `<button class="btn btn-sm btn-primary binding-btn" type="button" data-action="bind-oauth" data-slug="${e(provider.slug)}">${icon('link')}绑定</button>`}
              </div>`).join('')}</div>
              <p class="field-hint binding-note">绑定关系仅用于第三方快捷登录；解绑不会影响账号密码、个人资料与已有文件。</p>`
              : `<div class="inline-note binding-empty">${icon('link', 14)} 管理员尚未启用 OAuth 服务商，启用后这里会列出可绑定的第三方账号。</div>`}
          </div>
        </section>

        <section class="card profile-card">
          <div class="card-head"><div><h2>登录会话</h2><p>管理当前设备与其他设备的登录状态</p></div><span class="tag">${isRootAdmin ? '管理员会话' : '账号会话'}</span></div>
          <div class="card-body">
            <div class="session-summary">
              <div><span>当前界面</span><strong>${e(sessionLabel)}</strong></div>
              <div><span>最近登录</span><strong>${user.last_login_at ? e(fmtDateTime(user.last_login_at)) : '—'}</strong></div>
              <div><span>登录 IP</span><strong class="mono">${e(user.last_login_ip || '—')}</strong></div>
            </div>
            <div class="toolbar profile-session-actions">
              ${isRootAdmin ? `<span class="inline-note">管理员账号可通过修改密码轮换全部管理端会话。</span>` : `<button class="btn btn-danger" type="button" data-action="logout-all">${icon('logout')}退出全部设备</button>`}
              <button class="btn" type="button" data-action="logout">${icon('logout')}退出当前登录</button>
            </div>
            ${isRootAdmin ? '' : '<p class="field-hint">“退出全部设备”会重置当前账号的登录会话；OAuth 绑定关系和个人文件不受影响。</p>'}
          </div>
        </section>
      </div>
    </div>`;
}

/* ------------------------------ 管理端 ------------------------------ */

function adminOverviewHtml(data) {
  const users = data.users || {};
  const files = data.files || {};
  const today = data.today || {};
  const ip = data.ip2region || {};
  const auth = data.auth || {};
  const captcha = data.captcha || {};
  const blacklist = data.blacklist || {};
  const limits = data.limits || {};
  const trend = Array.isArray(data.trend) ? data.trend : [];
  const uploadsToday = Number(today.uploads || 0);
  const downloadsToday = Number(today.downloads || 0);
  const uploadsMax = Math.max(1, ...trend.map((point) => Number(point.uploads || 0)));
  const downloadsMax = Math.max(1, ...trend.map((point) => Number(point.downloads || 0)));
  const maxTrend = Math.max(uploadsMax, downloadsMax);
  const sumUploads = trend.reduce((sum, point) => sum + Number(point.uploads || 0), 0);
  const sumDownloads = trend.reduce((sum, point) => sum + Number(point.downloads || 0), 0);
  const sumUploadBytes = trend.reduce((sum, point) => sum + Number(point.upload_bytes || 0), 0);
  const sumDownloadBytes = trend.reduce((sum, point) => sum + Number(point.download_bytes || 0), 0);
  const ipv4Ready = !!(ip.ipv4 && ip.ipv4.ready);
  const ipv6Ready = !!(ip.ipv6 && ip.ipv6.ready);
  const ipStatusText = ipv4Ready && ipv6Ready ? 'IPv4 · IPv6 内置' : (ipv4Ready || ipv6Ready ? 'IP 库部分就绪' : 'IP 库未就绪');
  const storageUsed = Number(files.storage_used || 0);
  const storageLimit = Number(files.storage_limit || 0);
  const storagePct = storageLimit > 0 ? Math.min(100, (storageUsed / storageLimit) * 100) : 0;
  const storageCls = storagePct >= 90 ? 'danger' : storagePct >= 70 ? 'warn' : '';
  const regions = Array.isArray(data.top_regions) ? data.top_regions : [];
  const captchaLabel = captcha.ready ? (captcha.provider === 'geetest' ? '极验生效中' : 'Cap 生效中') : (captcha.enabled ? '配置不完整' : '未启用');
  const blacklistActive = Number(blacklist.active || 0);
  const blacklistLabel = blacklistActive > 0 ? `${blacklistActive} 条生效` : (blacklist.enabled === false ? '已关闭' : '当前无受限');
  const trendChart = trend.map((point) => {
    const uploads = Number(point.uploads || 0);
    const downloads = Number(point.downloads || 0);
    const uHeight = uploads ? Math.max(8, Math.round((uploads / maxTrend) * 100)) : 0;
    const dHeight = downloads ? Math.max(8, Math.round((downloads / maxTrend) * 100)) : 0;
    return `<div class="trend-col">
      <div class="trend-bars" aria-hidden="true">
        <span class="trend-bar is-upload" style="height:${uHeight}%" title="上传 ${uploads} 次 · ${fmtBytes(point.upload_bytes)}"></span>
        <span class="trend-bar is-download" style="height:${dHeight}%" title="下载 ${downloads} 次 · ${fmtBytes(point.download_bytes)}"></span>
      </div>
      <div class="trend-day">${e(point.weekday || '')}<small>${e(point.label || '')}</small></div>
    </div>`;
  }).join('');
  return `
    <div class="stack overview-page">
      <div class="stat-grid overview-stats">
        ${statCard('注册用户', Number(users.total || 0).toLocaleString('zh-CN'), `${users.active || 0} 正常 · ${users.disabled || 0} 禁用`, true, 'users')}
        ${statCard('分享总数', Number(files.total || 0).toLocaleString('zh-CN'), `占用 ${fmtBytes(storageUsed)}`, false, 'folder')}
        ${statCard('今日上传', uploadsToday.toLocaleString('zh-CN'), `${fmtBytes(today.upload_bytes)} · 游客 ${today.guest_uploads || 0}`, false, 'upload')}
        ${statCard('今日下载', downloadsToday.toLocaleString('zh-CN'), `${fmtBytes(today.download_bytes)} · 游客 ${today.guest_downloads || 0}`, false, 'download')}
      </div>

      <div class="overview-grid overview-main-grid">
        <section class="card overview-trend-card">
          <div class="card-head">
            <div><h2>近 7 日访问趋势</h2><p>上传与下载请求次数，按天汇总</p></div>
            <div class="chart-legend"><span class="legend-dot is-upload"></span>上传<span class="legend-dot is-download"></span>下载</div>
          </div>
          <div class="card-body">
            <div class="trend-chart" role="img" aria-label="近 7 日上传与下载趋势">${trendChart}</div>
            <div class="trend-summary">
              <div><span>7 日上传</span><strong>${sumUploads.toLocaleString('zh-CN')}</strong><small>${fmtBytes(sumUploadBytes)}</small></div>
              <div><span>7 日下载</span><strong>${sumDownloads.toLocaleString('zh-CN')}</strong><small>${fmtBytes(sumDownloadBytes)}</small></div>
              <div><span>今日互动</span><strong>${(uploadsToday + downloadsToday).toLocaleString('zh-CN')}</strong><small>上传 + 下载</small></div>
            </div>
          </div>
        </section>

        <section class="card overview-access-card">
          <div class="card-head"><div><h2>准入与防护</h2><p>当前站点策略与人机验证状态</p></div><span class="quiet-badge">${captcha.ready ? '验证已就绪' : '基础限频'}</span></div>
          <div class="card-body">
            <div class="status-grid">
              ${overviewStatus('游客上传', auth.open_upload ? '允许' : '仅登录', auth.open_upload ? 'warn' : 'ok')}
              ${overviewStatus('游客下载', auth.download_require_login ? '需登录' : '可直接取件', auth.download_require_login ? 'ok' : '')}
              ${overviewStatus('用户注册', auth.register_enabled ? '已开放' : '仅管理员', auth.register_enabled ? 'accent' : '')}
              ${overviewStatus('SMTP', auth.smtp_verified ? '已验证' : (auth.smtp_configured ? '未测试' : '未配置'), auth.smtp_verified ? 'ok' : 'warn')}
              ${overviewStatus('OAuth', auth.oauth_login_enabled ? '已开启' : '未开启', auth.oauth_login_enabled ? 'ok' : '')}
              ${overviewStatus('人机验证', captchaLabel, captcha.ready ? 'ok' : (captcha.enabled ? 'warn' : ''))}
              ${overviewStatus('IP 黑名单', blacklistLabel, blacklistActive > 0 ? 'warn' : '')}
              ${overviewStatus('日志保留', `${data.log_retention_days || 90} 天`, '')}
            </div>
            <div class="limit-strip">
              <span class="limit-chip">登录 <b>${limits.login_count || '-'}</b> 次 / ${limits.login_minute || '-'} 分钟</span>
              <span class="limit-chip">上传 <b>${limits.upload_count || '-'}</b> 次 / ${limits.upload_minute || '-'} 分钟</span>
              <span class="limit-chip">取件 <b>${limits.error_count || '-'}</b> 次 / ${limits.error_minute || '-'} 分钟</span>
            </div>
            <p class="overview-note">超过限频后${captcha.ready ? '将自动弹出人机验证，验证通过即可继续操作' : '会暂时拒绝请求，可在「登录验证」配置 Cap 或极验'}。</p>
          </div>
        </section>
      </div>

      <div class="overview-grid overview-secondary-grid">
        <section class="card overview-region-card">
          <div class="card-head"><div><h2>近 7 天来源地区</h2><p>按近 7 天访问日志汇总高频来源，用于异常溯源</p></div><span class="quiet-badge">${e(ipStatusText)}</span></div>
          <div class="card-body">
            ${regions.length
              ? `<div class="region-tags">${regions.map((row, index) => `<span class="region-pill ${index === 0 ? 'is-top' : ''}"><span>${e(displayRegion(row.region) || '未知地区')}</span><b>${Number(row.count || 0).toLocaleString('zh-CN')}</b></span>`).join('')}</div>`
              : emptyBlock('近 7 天暂无来源数据', '有访问记录后会自动汇总归属地')}
            ${!ipv4Ready || !ipv6Ready ? '<p class="overview-note">地理解析库未完整内置，请前往「地理解析」查看状态。</p>' : ''}
          </div>
        </section>

        <section class="card overview-storage-card">
          <div class="card-head"><div><h2>存储概览</h2><p>站点文件占用与用户状态</p></div><span class="quiet-badge mono">${e(files.storage_backend || 'local')}</span></div>
          <div class="card-body">
            <div class="storage-head">
              <div><strong>${fmtBytes(storageUsed)}</strong><span> / ${storageLimit > 0 ? fmtBytes(storageLimit) : '不限'}</span></div>
              <span>${storageLimit > 0 ? `${storagePct.toFixed(1)}%` : '未设上限'}</span>
            </div>
            <div class="progress ${storageCls}"><span style="width:${storagePct}%"></span></div>
            <div class="storage-facts">
              <div><span>分享总数</span><strong>${Number(files.total || 0).toLocaleString('zh-CN')}</strong></div>
              <div><span>正常用户</span><strong>${Number(users.active || 0).toLocaleString('zh-CN')}</strong></div>
              <div><span>禁用用户</span><strong>${Number(users.disabled || 0).toLocaleString('zh-CN')}</strong></div>
              <div><span>用户总数</span><strong>${Number(users.total || 0).toLocaleString('zh-CN')}</strong></div>
            </div>
          </div>
        </section>
      </div>
    </div>`;
}

function adminUsersHtml(data) {
  const list = listState('admin/users', {});
  (data.data || []).forEach((user) => { state.cache.users[user.id] = user; });
  return `
    <div class="card">
      <div class="card-head"><div><h2>用户列表</h2><p>共 ${data.total || 0} 个用户</p></div>
        <button class="btn btn-primary btn-sm" type="button" data-action="user-create">${icon('plus')}新建用户</button></div>
      <div class="card-body" style="padding-bottom:0">
        <form class="toolbar" data-filter="admin/users">
          <input class="input" name="keyword" value="${e(list.keyword || '')}" placeholder="用户名 / 邮箱" aria-label="搜索用户名或邮箱">
          <select class="select" name="status" aria-label="按账号状态筛选">
            <option value="" ${!list.status ? 'selected' : ''}>全部状态</option>
            <option value="active" ${list.status === 'active' ? 'selected' : ''}>正常</option>
            <option value="disabled" ${list.status === 'disabled' ? 'selected' : ''}>禁用</option>
          </select>
          <select class="select" name="role" aria-label="按用户角色筛选">
            <option value="" ${!list.role ? 'selected' : ''}>全部角色</option>
            <option value="user" ${list.role === 'user' ? 'selected' : ''}>普通用户</option>
            <option value="admin" ${list.role === 'admin' ? 'selected' : ''}>管理员</option>
          </select>
          <button class="btn" type="submit">${icon('search')}筛选</button>
        </form>
      </div>
      <div class="table-wrap"><table>
        <thead><tr><th>用户</th><th>角色</th><th>状态</th><th>今日流量</th><th>文件</th><th>最近登录</th><th></th></tr></thead>
        <tbody>${(data.data || []).map((user) => {
          const today = user.today || {};
          const loginRegion = displayRegion(user.last_login_region) || user.last_login_ip || '';
          return `<tr>
            <td class="col-truncate">${stackCell(user.username, user.email || '未设置邮箱', 'cell-sub')}</td>
            <td class="nowrap">${user.role === 'admin' ? badge('管理员', 'accent') : badge('用户', '')}</td>
            <td class="nowrap">${userStatusBadge(user)}${isLocked(user) ? ` ${badge('临时锁定', 'warning')}` : ''}</td>
            <td class="cell-sub nowrap">↑ ${fmtBytes(today.upload_bytes)}<br>↓ ${fmtBytes(today.download_bytes)}</td>
            <td class="nowrap">${Number(user.file_count || 0)}</td>
            <td class="col-truncate">${user.last_login_at ? stackCell(fmtDateTime(user.last_login_at), loginRegion, 'cell-sub', { compact: true }) : '<span class="cell-sub">—</span>'}</td>
            <td class="actions-cell"><div class="actions">
              <button class="btn btn-sm" type="button" data-action="user-edit" data-id="${user.id}">${icon('edit')}编辑</button>
              <button class="btn btn-sm" type="button" data-action="user-reset" data-id="${user.id}" data-name="${e(user.username)}">${icon('key')}密码</button>
              ${isLocked(user) ? `<button class="btn btn-sm" type="button" data-action="user-unlock" data-id="${user.id}" data-name="${e(user.username)}">${icon('check')}解锁</button>` : ''}
              <button class="btn btn-sm" type="button" data-action="user-force-logout" data-id="${user.id}" data-name="${e(user.username)}" aria-label="强制 ${e(user.username)} 下线" title="强制下线">${icon('logout')}</button>
              <button class="btn btn-sm btn-danger" type="button" data-action="user-delete" data-id="${user.id}" data-name="${e(user.username)}" aria-label="删除用户 ${e(user.username)}" title="删除用户">${icon('trash')}</button>
            </div></td>
          </tr>`;
        }).join('') || `<tr><td colspan="7">${emptyBlock('暂无用户')}</td></tr>`}</tbody>
      </table></div>
      ${pager(data, 'admin/users')}
    </div>`;
}

function fileStatusBadge(row) {
  if (row.is_expired || row.status === 'expired') return badge('已过期', 'warning');
  return badge('有效', 'success');
}

function ownerBadge(row) {
  if (row.owner_id === null || row.owner_id === undefined) return badge('游客', '');
  if (row.owner_id === 0 || row.owner_is_admin) return badge('管理员', 'accent');
  return badge('用户', 'success');
}

function adminFilesHtml(data) {
  const list = listState('admin/files', {});
  return `
    <div class="card">
      <div class="card-head"><div><h2>全站文件</h2><p>共 ${data.total || 0} 条分享 · 每条文件都标明责任人与上传用户昵称（管理员 / 游客 / 对应用户）</p></div><button class="btn btn-sm" type="button" data-action="reload">${icon('refresh')}刷新</button></div>
      <div class="card-body" style="padding-bottom:0">
        <form class="toolbar" data-filter="admin/files">
          <input class="input" name="keyword" value="${e(list.keyword || '')}" placeholder="文件名 / 口令 / 责任人 / 昵称" aria-label="搜索文件名、口令、责任人、用户昵称">
          <select class="select" name="owner" aria-label="按责任人筛选">
            <option value="" ${!list.owner ? 'selected' : ''}>全部责任人</option>
            <option value="admin" ${list.owner === 'admin' ? 'selected' : ''}>管理员</option>
            <option value="guest" ${list.owner === 'guest' ? 'selected' : ''}>游客</option>
            <option value="user" ${list.owner === 'user' ? 'selected' : ''}>普通用户</option>
          </select>
          <select class="select" name="status" aria-label="按分享状态筛选">
            <option value="" ${!list.status ? 'selected' : ''}>全部状态</option>
            <option value="active" ${list.status === 'active' ? 'selected' : ''}>有效</option>
            <option value="expired" ${list.status === 'expired' ? 'selected' : ''}>已过期</option>
          </select>
          <button class="btn" type="submit">${icon('search')}筛选</button>
        </form>
      </div>
      <div class="table-wrap"><table>
        <thead><tr><th>文件</th><th>口令</th><th>责任人</th><th>用户昵称</th><th>大小</th><th>状态</th><th>到期</th><th>取件</th><th>创建时间</th><th></th></tr></thead>
        <tbody>${(data.data || []).map((row) => `<tr>
          <td class="col-truncate">${stackCell(row.name || row.prefix + row.suffix, `${row.is_text ? '文本' : '文件'}${row.is_chunked ? ' · 分片' : ''}`, 'cell-sub')}</td>
          <td class="nowrap"><button class="badge mono code-copy" type="button" data-action="copy" data-value="${e(row.code)}" aria-label="复制口令 ${e(row.code)}" title="点击复制口令">${e(row.code)}${icon('copy')}</button></td>
          <td class="nowrap">${ownerBadge(row)}</td>
          <td class="nowrap">${row.owner_nickname ? e(row.owner_nickname) : '<span class="cell-sub">—</span>'}</td>
          <td class="nowrap">${fmtBytes(row.size)}</td>
          <td class="nowrap">${fileStatusBadge(row)}</td>
          <td class="cell-sub nowrap">${row.expired_at ? fmtDateTime(row.expired_at) : '—'}</td>
          <td class="nowrap">${Number(row.used_count || 0)}</td>
          <td class="cell-sub nowrap">${fmtDateTime(row.created_at)}</td>
          <td class="actions-cell"><div class="actions">
            ${!row.is_expired ? `<button class="btn btn-sm btn-square" type="button" data-action="admin-file-download" data-id="${row.id}" data-name="${e(row.name || row.code)}" data-text="${row.is_text ? '1' : '0'}" aria-label="下载 ${e(row.name || row.code)}" title="管理员审查下载（不计入取件次数）">${icon('download')}</button>` : ''}
            <button class="btn btn-sm btn-square btn-danger" type="button" data-action="admin-file-delete" data-id="${row.id}" data-name="${e(row.name || row.code)}" aria-label="删除 ${e(row.name || row.code)}" title="删除分享">${icon('trash')}</button>
          </div></td>
        </tr>`).join('') || `<tr><td colspan="10">${emptyBlock('暂无文件')}</td></tr>`}</tbody>
      </table></div>
      ${pager(data, 'admin/files')}
    </div>`;
}

function switchRow(name, label, description, checked, attrs = '', lockHint = '') {
  return `<div class="switch-row">
    <div class="switch-copy"><strong>${e(label)}</strong><span>${e(description)}</span><span class="switch-lock-hint"${lockHint ? '' : ' hidden'}>${e(lockHint)}</span></div>
    <label class="switch"><input type="checkbox" name="${name}" aria-label="${e(label)}" ${checked ? 'checked' : ''} ${attrs}><i></i></label>
  </div>`;
}

function numberField(label, name, value, hint = '', attrs = '') {
  return `<div class="field"><label for="setting-${name}">${e(label)}</label>
    <input class="input" id="setting-${name}" type="number" name="${name}" value="${e(value)}" ${attrs}>
    ${hint ? `<p class="field-hint">${e(hint)}</p>` : ''}</div>`;
}

function listToText(value) {
  if (Array.isArray(value)) return value.join(', ');
  return value == null ? '' : String(value);
}

function expireStyleChecks(styles) {
  const selected = new Set(Array.isArray(styles) ? styles : []);
  const labels = { day: '天', hour: '小时', minute: '分钟', count: '取件次数' };
  return Object.entries(labels).map(([key, label]) =>
    `<label class="check"><input type="checkbox" name="expire_style" value="${key}" ${selected.has(key) ? 'checked' : ''}> ${label}</label>`
  ).join('');
}

function expireStyleSelect(styles, selected) {
  const available = Array.isArray(styles) && styles.length
    ? styles.filter((style) => style !== 'forever')
    : ['day', 'hour', 'minute', 'count'];
  const labels = { day: '天', hour: '小时', minute: '分钟', count: '取件次数' };
  const active = available.includes(selected) ? selected : available[0];
  return available.map((style) => `<option value="${e(style)}" ${style === active ? 'selected' : ''}>${e(labels[style] || style)}</option>`).join('');
}

function settingsActions(label = '保存设置') {
  return `<div class="form-actions"><button class="btn btn-primary" type="submit">${icon('check')}${e(label)}</button></div>`;
}

function adminSiteHtml(authData, cfg) {
  const values = (authData && authData.values) || {};
  const data = cfg || {};
  const v = (key, fallback = '') => e(data[key] ?? fallback);
  return `
    <div class="stack settings-page">
      <nav class="section-nav" aria-label="站点外观分区">
        <button type="button" data-action="scroll-to" data-target="site-basic">站点信息</button>
        <button type="button" data-action="scroll-to" data-target="site-public">公开页外观</button>
        <button type="button" data-action="scroll-to" data-target="site-notice">站点公告与 SEO</button>
        <button type="button" data-action="scroll-to" data-target="site-custom">页脚与自定义代码</button>
      </nav>
      <form data-form="auth-settings" id="site-basic" class="card settings-section">
        <div class="card-head"><div><h2>站点信息</h2><p>显示在登录页、控制台与公开配置中</p></div><span class="tag">基础信息</span></div>
        <div class="card-body">
          <div class="form-grid">
            <div class="field"><label for="setting-name">站点名称</label><input class="input" id="setting-name" name="name" value="${e(values.name || '')}" required></div>
            <div class="field"><label for="setting-site_icon">站点图标 URL</label><input class="input" id="setting-site_icon" name="site_icon" value="${e(values.site_icon || '')}" placeholder="/favicon.ico 或 https://..."></div>
            <div class="field full"><label for="setting-description">站点描述</label><input class="input" id="setting-description" name="description" value="${e(values.description || '')}"></div>
            <div class="field full"><label for="setting-public_url">站点公开地址</label><input class="input" id="setting-public_url" name="public_url" value="${e(values.public_url || '')}" placeholder="https://files.example.com"><p class="field-hint">用于生成 OAuth 回调地址；反向代理或自定义域名部署时建议填写，留空则按请求 Host 推断</p></div>
            <div class="field full"><label for="setting-page_explain">分享页说明</label><textarea class="textarea" id="setting-page_explain" name="page_explain" rows="4">${e(values.page_explain || '')}</textarea><p class="field-hint">显示在公开取件页与发送页卡片底部；留空不显示，支持换行</p></div>
          </div>
        </div>
        ${settingsActions('保存站点信息')}
      </form>

      <form data-form="advanced-settings" id="site-public" class="card settings-section">
        <div class="card-head"><div><h2>公开页外观</h2><p>背景图与遮罩仅影响公开取件 / 发送页面，控制台保持纸质主题</p></div><span class="tag">公开页</span></div>
        <div class="card-body">
          <div class="form-grid">
            <div class="field"><label for="advanced-background">公开页背景图 URL</label><input class="input" id="advanced-background" name="background" value="${v('background')}" placeholder="留空使用默认纸质背景"></div>
            <div class="field"><label for="advanced-opacity">背景遮罩不透明度</label><input class="input" id="advanced-opacity" name="opacity" type="number" min="0.1" max="1" step="0.05" value="${v('opacity', 0.9)}"><p class="field-hint">范围 0.1 - 1.0；有背景图时生效</p></div>
          </div>
        </div>
        ${settingsActions('保存公开页外观')}
      </form>
      ${adminNoticeHtml(cfg)}
      ${adminCustomHtml(cfg)}
    </div>`;
}

function adminNoticeHtml(cfg) {
  const data = cfg || {};
  const v = (key, fallback = '') => e(data[key] ?? fallback);
  return `
    <form data-form="advanced-settings" id="site-notice" class="card settings-section">
      <div class="card-head"><div><h2>站点公告与 SEO</h2><p>公告显示在公开页通知弹窗中；关键词与 robots 影响搜索引擎</p></div><span class="tag">公开内容</span></div>
      <div class="card-body">
        <div class="form-grid">
          <div class="field"><label for="advanced-notify_title">公告标题</label><input class="input" id="advanced-notify_title" name="notify_title" value="${v('notify_title')}"></div>
          <div class="field"><label for="advanced-keywords">站点关键词</label><input class="input" id="advanced-keywords" name="keywords" value="${v('keywords')}"><p class="field-hint">用于 SEO，逗号分隔</p></div>
          <div class="field full"><label for="advanced-notify_content">公告内容</label><textarea class="textarea" id="advanced-notify_content" name="notify_content" rows="5">${v('notify_content')}</textarea><p class="field-hint">支持简单 HTML（a、b、strong、em、br、p、ul / ol / li、code 等，自动过滤脚本与内联样式）；标题或内容为空时公开页不显示公告</p></div>
          <div class="field full"><label for="advanced-robots_text">robots.txt</label><textarea class="textarea" id="advanced-robots_text" name="robots_text" rows="4">${v('robots_text')}</textarea><p class="field-hint">访问 /robots.txt 时原样输出</p></div>
        </div>
      </div>
      ${settingsActions('保存公告与 SEO')}
    </form>`;
}

function adminCustomHtml(cfg) {
  const data = cfg || {};
  const v = (key, fallback = '') => e(data[key] ?? fallback);
  return `
    <form data-form="advanced-settings" id="site-custom" class="stack">
      <section class="card settings-section">
        <div class="card-head"><div><h2>页脚链接</h2><p>四项均可独立留空；未填写的不显示，全部留空时公开页不渲染页脚</p></div><span class="tag">公开页</span></div>
        <div class="card-body">
          <div class="form-grid">
            <div class="field">
              <label for="advanced-icp_number">自定义备案号</label>
              <input class="input" id="advanced-icp_number" name="icp_number" value="${v('icp_number')}" placeholder="例如：鄂ICP备2026000000号-1">
              <p class="field-hint">显示在公开页页脚，点击前往工信部备案查询（beian.miit.gov.cn）</p>
            </div>
            <div class="field">
              <label for="advanced-gongan_number">自定义公网安备</label>
              <input class="input" id="advanced-gongan_number" name="gongan_number" value="${v('gongan_number')}" placeholder="例如：鄂公网安备42000000000000号">
              <p class="field-hint">显示在公开页页脚，自动提取数字编号并链接到公安备案查询</p>
            </div>
            <div class="field">
              <label for="advanced-personal_homepage_url">自定义个人主页</label>
              <input class="input" id="advanced-personal_homepage_url" name="personal_homepage_url" value="${v('personal_homepage_url')}" placeholder="https://example.com">
              <p class="field-hint">填写后页脚显示「个人主页」链接；仅支持 http(s) 完整 URL</p>
            </div>
            <div class="field">
              <label for="advanced-personal_blog_url">自定义个人博客</label>
              <input class="input" id="advanced-personal_blog_url" name="personal_blog_url" value="${v('personal_blog_url')}" placeholder="https://blog.example.com">
              <p class="field-hint">填写后页脚显示「个人博客」链接；仅支持 http(s) 完整 URL</p>
            </div>
          </div>
        </div>
      </section>

      <section class="card settings-section">
        <div class="card-head"><div><h2>自定义 CSS</h2><p>在控制台与公开页的 &lt;head&gt; 中先于首屏绘制加载，可覆盖主题样式或通过 @font-face 设置字体</p></div><span class="tag">全局 · 256 KB</span></div>
        <div class="card-body">
          <div class="field">
            <label for="advanced-custom_css">CSS 代码</label>
            <textarea class="textarea code-editor" id="advanced-custom_css" name="custom_css" rows="12" spellcheck="false" placeholder="/* 例如：@font-face { font-family: ...; font-display: block; } */">${v('custom_css')}</textarea>
            <p class="field-hint">保存后生成带内容版本号的地址并让浏览器长期缓存；留空即关闭。主题字体变量：控制台 --font-body / --font-display，公开页 --p-font-body / --p-font-display。&lt;head&gt; 提前加载的是样式表，远程字体仍按 font-display 加载；不希望先显示回退字体时请使用 font-display: block 并按需预加载字体</p>
          </div>
        </div>
      </section>

      <section class="card settings-section">
        <div class="card-head"><div><h2>自定义 JS</h2><p>以 defer 方式在页面脚本之后加载，适用于统计、字体预加载或交互增强</p></div><span class="tag">全局 · 256 KB</span></div>
        <div class="card-body">
          <div class="field">
            <label for="advanced-custom_js">JavaScript 代码</label>
            <textarea class="textarea code-editor" id="advanced-custom_js" name="custom_js" rows="12" spellcheck="false" placeholder="// 页面加载后执行">${v('custom_js')}</textarea>
            <p class="field-hint">仅在管理员主动配置后加载；请只粘贴可信代码。留空即关闭，保存后页面会自动刷新以应用新的 CSS / JS。若自定义 CSS / JS 导致控制台不可见或异常，请访问 <code>/console/?safe=1</code> 进入安全模式（跳过自定义代码），登录后在「站点外观」清空配置</p>
          </div>
        </div>
      </section>

      <div class="settings-actions">
        <span class="settings-actions-hint">页脚链接随公开页 HTML 直接渲染，无额外请求；自定义 CSS / JS 使用版本化地址缓存到浏览器</span>
        <button class="btn btn-primary" type="submit">${icon('check')}保存页脚与自定义代码</button>
      </div>
    </form>`;
}

function adminStorageHtml(authData, cfg) {
  const values = (authData && authData.values) || {};
  const data = cfg || {};
  const v = (key, fallback = '') => e(data[key] ?? fallback);
  const secretPlaceholder = '留空表示保持当前值';
  const bytesToMb = (value) => {
    const bytes = Number(value || 0);
    return bytes > 0 ? Math.round((bytes / 1048576) * 10) / 10 : 0;
  };
  const type = String(data.file_storage || 'local');
  const hardDays = Math.max(1, Number(values.storage_hard_days) || 60);
  const panel = (key) => (type === key ? '' : ' hidden');
  return `
    <div class="stack settings-page">
      <form data-form="auth-settings" class="card settings-section">
        <div class="card-head"><div><h2>上传与取件策略</h2><p>控制单次分享有效期、取件次数、文件最终清理时间与自助续期</p></div><span class="tag">核心策略</span></div>
        <div class="card-body">
          <div class="form-grid">
            <div class="field">
              <label for="setting-code_generate_type">取件码类型</label>
              <select class="select" id="setting-code_generate_type" name="code_generate_type">
                <option value="secret" ${String(values.code_generate_type || 'secret') !== 'number' ? 'selected' : ''}>数字 + 字母（5 位）</option>
                <option value="number" ${String(values.code_generate_type || '') === 'number' ? 'selected' : ''}>纯数字（5 位）</option>
              </select>
              <p class="field-hint">决定新取件码生成方式与取件页校验；切换后旧格式取件码需切回原类型才能取件</p>
            </div>
            ${numberField('单文件大小上限（MB）', 'upload_size', bytesToMb(values.upload_size), '超过会被拒绝', 'min="1" step="1" data-unit="mb"')}
            ${numberField('站点存储总量上限（MB）', 'storage_limit', bytesToMb(values.storage_limit), '所有用户与游客共享；0 表示不限制', 'min="0" step="1" data-unit="mb"')}
            <div class="field full"><label for="setting-allowed_file_types">允许的文件类型</label><input class="input" id="setting-allowed_file_types" name="allowed_file_types" value="${e(listToText(values.allowed_file_types))}" placeholder="* 或 .zip, image/*"><p class="field-hint">逗号分隔，* 表示不限制</p></div>
          </div>

          <div class="settings-subsection">
            <h3>取件次数与保存时间</h3>
            <p class="field-hint" style="margin-bottom:12px">时间上限只限制单次分享可选的最长有效期；存储文件时间硬上限决定文件最终自动清理时间，即使按次分享仍有剩余次数且从未下载，超过硬上限也会清理。</p>
            <div class="form-grid">
              ${numberField('默认取件次数（次）', 'default_download_limit', values.default_download_limit ?? 20, '按天 / 小时 / 分钟分享时默认允许的取件次数，1-100 次', 'min="1" max="100"')}
              ${numberField('取件次数上限（次）', 'max_expire_count', values.max_expire_count ?? 100, '单次分享最多允许设置的取件次数，1-100 次', 'min="1" max="100"')}
              ${numberField('分享时间上限（天）', 'max_save_seconds', Math.round(Number(values.max_save_seconds || 604800) / 86400), `单次限时分享最长可选有效期，1-30 天且不超过存储时间硬上限（当前 ${hardDays} 天）`, `min="1" max="${Math.min(30, hardDays)}" step="1" data-unit="days"`)}
              ${numberField('存储文件时间硬上限（天）', 'storage_hard_days', values.storage_hard_days ?? 60, '超过该天数自动必然清理，默认 60 天，1-365 天', 'min="1" max="365"')}
              ${numberField('文件续期默认天数（天）', 'file_renew_days', values.file_renew_days ?? 7, '续期默认填入天数，不能超过存储时间硬上限；续期后硬上限从续期时刻重新计算，新到期时间不超过硬上限', `min="1" max="${hardDays}"`)}
            </div>
          </div>

          <div class="settings-subsection">
            <h3>文件自助续期</h3>
            <p class="field-hint" style="margin-bottom:12px">续期天数只要不超过存储时间硬上限即可；续期成功后硬上限从续期时刻重新计算（续期时刻 + 硬上限天数），新的到期时间不会超过该硬上限，也不会重置已用取件次数。用户账号永久有效，无需续期。</p>
            ${switchRow('self_renew_enabled', '允许用户自助续期文件', '关闭后只能由管理员调整文件到期时间', Number(values.self_renew_enabled) === 1)}
          </div>

          <details class="settings-details">
            <summary>高级上传设置（切片上传、会话清理与接口限制）</summary>
            <div class="settings-details-body">
              <div class="form-grid">
                ${numberField('未完成上传保留（小时）', 'chunk_expire_hours', values.chunk_expire_hours ?? 24, '预签名上传与未完成分片上传会话的清理时间，1-168 小时', 'min="1" max="168"')}
                ${numberField('单次上传最多分片数', 'max_chunk_count', values.max_chunk_count ?? 1000, '0 表示不限制；防止极小分片刷记录', 'min="0" max="100000"')}
                ${numberField('单个分片大小上限（MB）', 'max_chunk_size', bytesToMb(values.max_chunk_size), '0 表示不限制；控制台按 5 MB 分片', 'min="0" step="1" data-unit="mb"')}
                ${numberField('分片上传最大并发数', 'max_concurrent_chunk_uploads', values.max_concurrent_chunk_uploads ?? 4, '0 表示不限制；忙时客户端可稍后继续', 'min="0" max="256"')}
                ${numberField('MCP 请求体上限（MB）', 'mcp_max_body_size', bytesToMb(values.mcp_max_body_size), 'Base64 上传请求体上限；0 表示不额外限制', 'min="0" max="64" step="1" data-unit="mb"')}
              </div>
              ${switchRow('enable_chunk', '启用切片上传', '大文件分片上传；需要存储后端支持', Number(values.enable_chunk) === 1)}
            </div>
          </details>
        </div>
        ${settingsActions('保存上传与取件策略')}
      </form>

      <form data-form="advanced-settings" class="card settings-section">
        <div class="card-head"><div><h2>存储后端</h2><p>切换存储后端不会自动迁移已有文件；请先在测试环境验证</p></div><span class="tag mono">${e(type)}</span></div>
        <div class="card-body">
          <div class="form-grid">
            <div class="field"><label for="advanced-file_storage">存储类型</label>
              <select class="select" id="advanced-file_storage" name="file_storage" data-storage-type>
                <option value="local" ${type === 'local' ? 'selected' : ''}>本地磁盘（local）</option>
                <option value="s3" ${type === 's3' ? 'selected' : ''}>S3 / 兼容对象存储（s3）</option>
                <option value="webdav" ${type === 'webdav' ? 'selected' : ''}>WebDAV</option>
                <option value="onedrive" ${type === 'onedrive' ? 'selected' : ''}>OneDrive</option>
                <option value="opendal" ${type === 'opendal' ? 'selected' : ''}>OpenDAL（opendal）</option>
              </select>
            </div>
            <div class="field"><label for="advanced-storage_path">本地存储子目录</label><input class="input" id="advanced-storage_path" name="storage_path" value="${v('storage_path')}" placeholder="留空使用默认目录"><p class="field-hint">仅本地磁盘存储使用；文件写入 data/share 目录</p></div>
          </div>
          <div class="settings-subsection" data-storage-panel="s3"${panel('s3')}>
            <h3>S3 / 兼容对象存储</h3>
            <div class="form-grid">
              <div class="field"><label for="advanced-s3_access_key_id">Access Key ID</label><input class="input" id="advanced-s3_access_key_id" name="s3_access_key_id" value="${v('s3_access_key_id')}" autocomplete="off"></div>
              <div class="field"><label for="advanced-s3_secret_access_key">Secret Access Key</label><input class="input" id="advanced-s3_secret_access_key" name="s3_secret_access_key" type="password" value="" placeholder="${secretPlaceholder}" autocomplete="new-password"></div>
              <div class="field"><label for="advanced-s3_bucket_name">存储桶名称</label><input class="input" id="advanced-s3_bucket_name" name="s3_bucket_name" value="${v('s3_bucket_name')}"></div>
              <div class="field"><label for="advanced-s3_endpoint_url">Endpoint URL</label><input class="input" id="advanced-s3_endpoint_url" name="s3_endpoint_url" value="${v('s3_endpoint_url')}" placeholder="https://s3.amazonaws.com"></div>
              <div class="field"><label for="advanced-s3_region_name">区域</label><input class="input" id="advanced-s3_region_name" name="s3_region_name" value="${v('s3_region_name', 'auto')}"></div>
              <div class="field"><label for="advanced-s3_signature_version">签名版本</label><select class="select" id="advanced-s3_signature_version" name="s3_signature_version"><option value="s3v2" ${data.s3_signature_version === 's3v2' ? 'selected' : ''}>S3v2</option><option value="s3v4" ${data.s3_signature_version === 's3v4' ? 'selected' : ''}>S3v4</option></select></div>
              <div class="field"><label for="advanced-s3_hostname">自定义域名</label><input class="input" id="advanced-s3_hostname" name="s3_hostname" value="${v('s3_hostname')}" placeholder="可选"></div>
              <div class="field"><label for="advanced-s3_addressing_style">地址风格</label><select class="select" id="advanced-s3_addressing_style" name="s3_addressing_style"><option value="auto" ${!data.s3_addressing_style || data.s3_addressing_style === 'auto' ? 'selected' : ''}>自动</option><option value="path" ${data.s3_addressing_style === 'path' ? 'selected' : ''}>Path-style</option><option value="virtual" ${data.s3_addressing_style === 'virtual' ? 'selected' : ''}>Virtual-host</option></select></div>
              <div class="field full"><label for="advanced-aws_session_token">Session Token</label><input class="input" id="advanced-aws_session_token" name="aws_session_token" type="password" value="" placeholder="${secretPlaceholder}" autocomplete="new-password"></div>
            </div>
            ${switchRow('s3_proxy', '通过服务端代理访问 S3', '适合对象存储需要隐藏或兼容性受限的场景', Number(data.s3_proxy) === 1)}
          </div>
          <div class="settings-subsection" data-storage-panel="webdav"${panel('webdav')}>
            <h3>WebDAV</h3>
            <div class="form-grid">
              <div class="field full"><label for="advanced-webdav_url">WebDAV 地址</label><input class="input" id="advanced-webdav_url" name="webdav_url" value="${v('webdav_url')}" placeholder="https://dav.example.com"></div>
              <div class="field"><label for="advanced-webdav_root_path">根路径</label><input class="input" id="advanced-webdav_root_path" name="webdav_root_path" value="${v('webdav_root_path', 'filebox_storage')}"></div>
              <div class="field"><label for="advanced-webdav_username">用户名</label><input class="input" id="advanced-webdav_username" name="webdav_username" value="${v('webdav_username')}" autocomplete="off"></div>
              <div class="field"><label for="advanced-webdav_password">密码</label><input class="input" id="advanced-webdav_password" name="webdav_password" type="password" value="" placeholder="${secretPlaceholder}" autocomplete="new-password"></div>
            </div>
            ${switchRow('webdav_proxy', '通过服务端代理访问 WebDAV', '', Number(data.webdav_proxy) === 1)}
          </div>
          <div class="settings-subsection" data-storage-panel="onedrive"${panel('onedrive')}>
            <h3>OneDrive</h3>
            <div class="form-grid">
              <div class="field"><label for="advanced-onedrive_domain">租户域名</label><input class="input" id="advanced-onedrive_domain" name="onedrive_domain" value="${v('onedrive_domain')}" placeholder="common 或租户域名"></div>
              <div class="field"><label for="advanced-onedrive_client_id">Client ID</label><input class="input" id="advanced-onedrive_client_id" name="onedrive_client_id" value="${v('onedrive_client_id')}" autocomplete="off"></div>
              <div class="field"><label for="advanced-onedrive_username">账号</label><input class="input" id="advanced-onedrive_username" name="onedrive_username" value="${v('onedrive_username')}" autocomplete="off"></div>
              <div class="field"><label for="advanced-onedrive_password">密码 / 密钥</label><input class="input" id="advanced-onedrive_password" name="onedrive_password" type="password" value="" placeholder="${secretPlaceholder}" autocomplete="new-password"></div>
              <div class="field"><label for="advanced-onedrive_root_path">根路径</label><input class="input" id="advanced-onedrive_root_path" name="onedrive_root_path" value="${v('onedrive_root_path', 'filebox_storage')}"></div>
            </div>
            ${switchRow('onedrive_proxy', '通过服务端代理访问 OneDrive', '', Number(data.onedrive_proxy) === 1)}
          </div>
          <div class="settings-subsection" data-storage-panel="opendal"${panel('opendal')}>
            <h3>OpenDAL</h3>
            <div class="form-grid">
              <div class="field"><label for="advanced-opendal_scheme">OpenDAL Scheme</label><input class="input" id="advanced-opendal_scheme" name="opendal_scheme" value="${v('opendal_scheme', 's3')}" placeholder="s3、gcs、azblob、oss..."></div>
            </div>
            <p class="field-hint">OpenDAL 各后端的详细连接参数（opendal_&lt;scheme&gt;_*）请通过环境变量或配置文件配置。</p>
          </div>
          <div class="inline-note" style="margin-top:16px">${icon('drive', 14)} 已有上传对象不会随存储后端切换而迁移；本地磁盘存储仍会把文件写入 data/share 目录。</div>
        </div>
        ${settingsActions('保存存储后端')}
      </form>

      <form data-form="advanced-settings" class="card settings-section">
        <div class="card-head"><div><h2>MCP 接入</h2><p>允许 AI 客户端通过 Streamable HTTP 调用分享能力</p></div><span class="tag">接口</span></div>
        <div class="card-body">
          ${switchRow('mcp_require_token', 'MCP 上传需要管理员 Token', '关闭后游客上传开启时允许免 Token 调用；关闭游客上传时仍强制验证 Token', Number(data.mcp_require_token) === 1)}
          <div class="field" style="margin-top:16px"><label for="advanced-mcp_endpoint">MCP 接口地址</label>
            <div class="input-row">
              <input class="input" id="advanced-mcp_endpoint" value="${e(location.origin + '/mcp')}" readonly>
              <button class="btn" type="button" data-action="copy" data-value="${e(location.origin + '/mcp')}">${icon('copy')}复制</button>
            </div>
            <p class="field-hint">传输协议：Streamable HTTP；提供 share_text 与 share_file 工具。请求体上限请在「存储策略」中调整。</p>
          </div>
        </div>
        ${settingsActions('保存 MCP 设置')}
      </form>
    </div>`;
}

function adminQuotaPolicyHtml(data) {
  const values = (data && data.values) || {};
  const bytesToMb = (value) => {
    const bytes = Number(value || 0);
    return bytes > 0 ? Math.round((bytes / 1048576) * 10) / 10 : 0;
  };
  const guestUploadAllowed = Number(values.open_upload) === 1;
  const guestDownloadOpen = Number(values.download_require_login) !== 1;
  const guestUploadAttrs = guestUploadAllowed ? '' : ' disabled';
  const guestDownloadAttrs = guestDownloadOpen ? '' : ' disabled';
  const guestUploadHint = guestUploadAllowed ? '游客每日可上传的总流量；0 表示不限制' : '游客上传已关闭，去「验证策略」开启后生效';
  const guestUploadCountHint = guestUploadAllowed ? '游客每日可上传的次数；0 表示不限制' : '游客上传已关闭，去「验证策略」开启后生效';
  const guestDownloadHint = guestDownloadOpen ? '游客每日可取件的总流量；0 表示不限制' : '游客下载需登录，关闭「取件需要登录」后生效';
  const guestDownloadCountHint = guestDownloadOpen ? '游客每日可取件的次数；0 表示不限制' : '游客下载需登录，关闭「取件需要登录」后生效';
  return `
    <form data-form="auth-settings" class="stack settings-page quota-policy-page">
      <div class="inline-note quota-policy-intro">
        ${icon('gauge', 16)}
        <div class="quota-policy-intro-copy">
          <strong>按身份分别控制额度</strong>
          <p>游客额度按来源 IP 统计（IPv6 按 /64 合并），登录用户默认额度可在「用户管理」中按账号单独覆盖；管理员不受每日额度限制。所有额度 0 表示不限制，保存后立即生效。</p>
          <div class="quota-policy-links">
            <span class="tag ${guestUploadAllowed ? 'tag-success' : ''}">游客上传：${guestUploadAllowed ? '允许' : '仅登录'}</span>
            <span class="tag ${guestDownloadOpen ? 'tag-success' : ''}">游客下载：${guestDownloadOpen ? '允许' : '需登录'}</span>
            <button class="btn btn-sm" type="button" data-nav="admin/auth">${icon('key')}调整游客上传 / 下载开关</button>
            <button class="btn btn-sm" type="button" data-nav="admin/storage">${icon('drive')}单文件与站点存储上限</button>
          </div>
        </div>
      </div>

      <div class="grid-2 quota-policy-grid">
        <section class="card settings-section">
          <div class="card-head"><div><h2>游客额度</h2><p>未登录访客按来源 IP 统计每日用量</p></div><span class="tag">${guestUploadAllowed || guestDownloadOpen ? '按 IP 统计' : '游客已关闭'}</span></div>
          <div class="card-body">
            <div class="form-grid">
              ${numberField('每日上传流量（MB）', 'guest_daily_upload_bytes', bytesToMb(values.guest_daily_upload_bytes), guestUploadHint, `min="0" step="0.1" data-unit="mb"${guestUploadAttrs}`)}
              ${numberField('每日上传次数（次）', 'guest_daily_upload_count', values.guest_daily_upload_count ?? 0, guestUploadCountHint, `min="0"${guestUploadAttrs}`)}
              ${numberField('每日下载流量（MB）', 'guest_daily_download_bytes', bytesToMb(values.guest_daily_download_bytes), guestDownloadHint, `min="0" step="0.1" data-unit="mb"${guestDownloadAttrs}`)}
              ${numberField('每日下载次数（次）', 'guest_daily_download_count', values.guest_daily_download_count ?? 0, guestDownloadCountHint, `min="0"${guestDownloadAttrs}`)}
            </div>
            <div class="inline-note quota-card-note">${icon('globe', 14)} 游客额度仅在「验证策略」允许游客上传 / 取件时生效；关闭的游客入口对应的额度不可编辑，已保存的数值会保留。达到额度后返回明确提示，不会影响已登录用户。</div>
          </div>
        </section>

        <section class="card settings-section">
          <div class="card-head"><div><h2>登录用户默认额度</h2><p>所有普通用户的默认值，可在「用户管理」中单独覆盖</p></div><span class="tag">可单用户覆盖</span></div>
          <div class="card-body">
            <div class="form-grid">
              ${numberField('每日上传流量（MB）', 'default_daily_upload_bytes', bytesToMb(values.default_daily_upload_bytes), '登录用户每日可上传的总流量；0 表示不限制', 'min="0" step="0.1" data-unit="mb"')}
              ${numberField('每日上传次数（次）', 'default_daily_upload_count', values.default_daily_upload_count ?? 0, '登录用户每日可上传的次数；0 表示不限制', 'min="0"')}
              ${numberField('每日下载流量（MB）', 'default_daily_download_bytes', bytesToMb(values.default_daily_download_bytes), '登录用户每日可取件的总流量；0 表示不限制', 'min="0" step="0.1" data-unit="mb"')}
              ${numberField('每日下载次数（次）', 'default_daily_download_count', values.default_daily_download_count ?? 0, '登录用户每日可取件的次数；0 表示不限制', 'min="0"')}
              ${numberField('累计下载流量（MB）', 'default_download_bytes_limit', bytesToMb(values.default_download_bytes_limit), '账号终身累计下载流量上限；0 表示不限制', 'min="0" step="0.1" data-unit="mb"')}
              ${numberField('存储空间（MB）', 'default_storage_bytes_limit', bytesToMb(values.default_storage_bytes_limit), '按当前持有文件计算；0 表示不限制', 'min="0" step="0.1" data-unit="mb"')}
            </div>
            <div class="inline-note quota-card-note">${icon('users', 14)} 每日额度按自然日（UTC+8）重置；累计下载与存储空间为持续限制。管理员账号不受以上额度限制。</div>
          </div>
        </section>
      </div>

      <div class="settings-actions">
        <span class="settings-actions-hint">游客额度按 IP 每日重置；登录用户默认额度修改后仅影响未单独覆盖的用户</span>
        <button class="btn btn-primary" type="submit">${icon('check')}保存额度策略</button>
      </div>
    </form>`;
}

function adminAuthHtml(data) {
  const values = (data && data.values) || {};
  const smtpVerified = !!(data && data.smtp_verified);
  const smtpConfigured = !!(data && data.smtp_configured);
  const oauthReady = !!(data && data.oauth_ready);
  const emailSwitchLock = smtpVerified ? '' : 'disabled';
  const oauthSwitchLock = oauthReady ? '' : 'disabled';
  const emailLockHint = smtpVerified
    ? ''
    : (smtpConfigured ? 'SMTP 尚未测试成功，请先前往「邮件服务」发送测试邮件并确认成功' : '请先前往「邮件服务」配置 SMTP 并通过测试');
  const oauthLockHint = oauthReady ? '' : '请先前往「三方接入」启用至少一个 OAuth 服务商';
  const emailRegisterReady = smtpVerified && Number(values.email_register_verify) === 1;
  const oauthRegisterReady = oauthReady && Number(values.oauth_register_enabled) === 1;
  const registerReady = emailRegisterReady || oauthRegisterReady;
  const otherLoginReady = (smtpVerified && Number(values.email_code_login_enabled) === 1)
    || (oauthReady && Number(values.oauth_login_enabled) === 1);
  const passwordChecked = Number(values.password_login_enabled) === 1;
  const passwordLocked = !otherLoginReady && passwordChecked;
  const passwordLockHint = otherLoginReady
    ? ''
    : (passwordChecked
      ? '至少保留一种登录方式：请先开启「邮箱验证码登录」或「OAuth 登录」'
      : '当前没有可用的普通用户登录方式，请开启密码登录或配置其他登录方式');
  return `
    <form data-form="auth-settings" class="stack settings-page" data-smtp-verified="${smtpVerified ? '1' : '0'}" data-smtp-configured="${smtpConfigured ? '1' : '0'}" data-oauth-ready="${oauthReady ? '1' : '0'}">
      <nav class="section-nav" aria-label="验证策略分区">
        <button type="button" data-action="scroll-to" data-target="auth-access">准入与注册</button>
        <button type="button" data-action="scroll-to" data-target="auth-session">会话与密码</button>
        <button type="button" data-action="scroll-to" data-target="auth-limits">频率限制</button>
      </nav>
      <section class="card settings-section" id="auth-access">
        <div class="card-head"><div><h2>准入与登录方式</h2><p>推荐组合：登录后上传、游客可下载；注册默认关闭</p></div><span class="tag">访问策略</span></div>
        <div class="card-body">
          ${switchRow('open_upload', '允许游客上传', '关闭后必须登录才能上传', Number(values.open_upload) === 1)}
          ${switchRow('download_require_login', '取件需要登录', '关闭时任何人拿到取件码都可下载', Number(values.download_require_login) === 1)}
          ${switchRow('register_enabled', '开放注册（总开关）', '关闭后登录页不显示注册入口；开启前至少配置邮箱注册或 OAuth 注册', registerReady && Number(values.register_enabled) === 1, registerReady ? '' : 'disabled', registerReady ? '' : '需先开启「邮箱注册（SMTP 已验证）」或「OAuth 自动注册（已启用服务商）」')}
          ${switchRow('email_register_verify', '邮箱注册（需要验证码）', '开启后注册页显示邮箱注册，需先完成 SMTP 配置并通过测试', smtpVerified && Number(values.email_register_verify) === 1, emailSwitchLock, emailLockHint)}
          ${switchRow('oauth_register_enabled', 'OAuth 自动注册', '第三方账号首次登录时自动创建本地用户；需启用至少一个 OAuth 服务商', oauthReady && Number(values.oauth_register_enabled) === 1, oauthSwitchLock, oauthLockHint)}
          ${switchRow('password_login_enabled', '允许密码登录', '关闭后普通用户只能使用 OAuth 登录（管理员始终可密码登录）', passwordChecked, `${passwordChecked ? 'data-password-armed="1"' : ''}${passwordLocked ? ' disabled' : ''}`, passwordLockHint)}
          ${switchRow('email_login_enabled', '允许邮箱 + 密码登录', '关闭后仍可用用户名 + 密码登录', smtpVerified && Number(values.email_login_enabled) === 1, emailSwitchLock, emailLockHint)}
          ${switchRow('email_code_login_enabled', '邮箱验证码登录', '允许不输入密码，用邮箱验证码登录，需先完成 SMTP 配置与测试', smtpVerified && Number(values.email_code_login_enabled) === 1, emailSwitchLock, emailLockHint)}
          ${switchRow('oauth_login_enabled', 'OAuth 登录', '显示已启用服务商的登录入口', oauthReady && Number(values.oauth_login_enabled) === 1, oauthSwitchLock, oauthLockHint)}
          ${switchRow('oauth_auto_link_email', '按邮箱自动绑定', '第三方邮箱与本地账号一致时自动绑定', oauthReady && Number(values.oauth_auto_link_email) === 1, oauthSwitchLock, oauthLockHint)}
          ${!smtpVerified ? `<div class="inline-note" style="margin-top:12px">${icon('mail', 14)} 邮箱注册、邮箱密码登录和验证码登录已强制关闭；请先配置 SMTP 并发送测试邮件验证成功后再开启。<button class="btn btn-sm" type="button" data-nav="admin/email" style="margin-left:8px">前往邮件服务</button></div>` : ''}
          ${!oauthReady ? `<div class="inline-note" style="margin-top:12px">${icon('link', 14)} 尚未启用任何 OAuth 服务商，OAuth 登录、自动注册与按邮箱自动绑定已锁定关闭。<button class="btn btn-sm" type="button" data-nav="admin/oauth" style="margin-left:8px">前往三方接入</button></div>` : ''}
          <div class="inline-note" style="margin-top:14px">${icon('link', 14)} OAuth 回调地址：<code>${e(String(values.public_url || location.origin).replace(/\/$/, '') + (data.oauth_callback_url || '/auth/oauth/callback'))}</code></div>
        </div>
      </section>

      <section class="card settings-section" id="auth-session">
        <div class="card-head"><div><h2>会话与密码</h2><p>账号永久有效；这里只控制登录会话有效期与密码长度</p></div><span class="tag">安全基线</span></div>
        <div class="card-body">
          <div class="form-grid">
            ${numberField('密码最小长度', 'password_min_length', values.password_min_length ?? 8, '6-64 位，修改后对新密码生效', 'min="6" max="64"')}
            ${numberField('用户登录有效期（天）', 'user_session_expire_days', values.user_session_expire_days ?? 3, 'Cookie 绝对过期，不随访问自动续期；1-30 天', 'min="1" max="30"')}
            ${numberField('管理员登录有效期（天）', 'admin_session_expire', Math.round(Number(values.admin_session_expire || 86400) / 86400), '1-7 天，绝对过期不自动续期', 'min="1" max="7" step="1" data-unit="days"')}
          </div>
          <div class="inline-note" style="margin-top:14px">${icon('shield', 14)} 用户账号永久有效，不会到期或被要求续期；文件分享仍必须有有效期与取件次数，文件续期策略在「存储策略」中配置。</div>
        </div>
      </section>

      <section class="card settings-section" id="auth-limits">
        <div class="card-head"><div><h2>请求频率限制</h2><p>超过次数后：已启用人机验证则先验证，否则暂时拒绝；重复失败达到阈值后自动临时拉黑 IP</p></div><span class="tag">限频防护</span></div>
        <div class="card-body">
          <div class="form-grid">
            ${numberField('取件 / 元数据最多次数', 'error_count', values.error_count ?? 10, '窗口内单个 IP 允许的取件与元数据请求次数，1-1000', 'min="1" max="1000"')}
            ${numberField('取件 / 元数据窗口（分钟）', 'error_minute', values.error_minute ?? 1, '1-1440 分钟', 'min="1" max="1440"')}
            ${numberField('登录最多次数', 'login_count', values.login_count ?? 5, '窗口内单个 IP 允许的登录尝试次数，1-1000', 'min="1" max="1000"')}
            ${numberField('登录窗口（分钟）', 'login_minute', values.login_minute ?? 15, '1-1440 分钟', 'min="1" max="1440"')}
            ${numberField('注册最多次数', 'register_count', values.register_count ?? 5, '窗口内单个 IP 允许的注册尝试次数，1-1000', 'min="1" max="1000"')}
            ${numberField('注册窗口（分钟）', 'register_minute', values.register_minute ?? 60, '1-1440 分钟', 'min="1" max="1440"')}
            ${numberField('上传最多次数', 'upload_count', values.upload_count ?? 10, '窗口内单个 IP 允许的上传次数，1-1000', 'min="1" max="1000"')}
            ${numberField('上传窗口（分钟）', 'upload_minute', values.upload_minute ?? 1, '1-1440 分钟', 'min="1" max="1440"')}
          </div>
        </div>
      </section>
      <div class="settings-actions">
        <span class="settings-actions-hint">保存后立即生效；修改登录方式前请确认已保留至少一种可用登录方式</span>
        <button class="btn btn-primary" type="submit">${icon('check')}保存验证策略</button>
      </div>
    </form>`;
}

function adminEmailHtml(data) {
  const values = (data && data.values) || {};
  const configured = !!(data && data.smtp_configured);
  const verified = !!(data && data.smtp_verified);
  const statusTag = verified ? badge('已配置 · 测试成功', 'success') : (configured ? badge('已配置 · 未测试', 'warning') : badge('未配置', 'warning'));
  return `
    <form data-form="auth-settings" class="card settings-section">
      <div class="card-head"><div><h2>SMTP 邮件服务</h2><p>用于注册验证码、验证码登录与密码重置；修改配置后必须重新测试</p></div>${statusTag}</div>
      <div class="card-body">
        ${configured && !verified ? `<div class="alert alert-info" style="margin-bottom:16px">SMTP 已填写但尚未测试成功。未通过测试前，邮箱注册、邮箱密码登录与验证码登录都会被锁定关闭；修改任意 SMTP 字段后也需要重新测试。</div>` : ''}
        ${switchRow('smtp_enabled', '启用 SMTP', '关闭后无法发送任何验证码邮件', Number(values.smtp_enabled) === 1)}
        <div class="form-grid" style="margin-top:16px">
          <div class="field"><label for="setting-smtp_host">SMTP 主机</label><input class="input" id="setting-smtp_host" name="smtp_host" value="${e(values.smtp_host || '')}" placeholder="smtp.example.com"></div>
          ${numberField('端口', 'smtp_port', values.smtp_port ?? 587, 'SSL 常用 465，STARTTLS 常用 587', 'min="1" max="65535"')}
          <div class="field"><label for="setting-smtp_username">用户名</label><input class="input" id="setting-smtp_username" name="smtp_username" value="${e(values.smtp_username || '')}" autocomplete="off"></div>
          <div class="field"><label for="setting-smtp_password">密码 / 授权码</label><input class="input" id="setting-smtp_password" name="smtp_password" type="password" value="${values.smtp_password === '••••••••' ? '' : e(values.smtp_password || '')}" placeholder="${values.smtp_password === '••••••••' ? '留空表示不修改' : ''}" autocomplete="new-password"></div>
          <div class="field"><label for="setting-smtp_from">发件地址</label><input class="input" id="setting-smtp_from" name="smtp_from" value="${e(values.smtp_from || '')}" placeholder="noreply@example.com"></div>
          <div class="field"><label for="setting-smtp_from_name">发件人名称</label><input class="input" id="setting-smtp_from_name" name="smtp_from_name" value="${e(values.smtp_from_name || '')}"></div>
          ${numberField('验证码有效期（秒）', 'email_code_ttl_seconds', values.email_code_ttl_seconds ?? 600, '60-3600 秒', 'min="60" max="3600"')}
          ${numberField('发送冷却（秒）', 'email_code_cooldown_seconds', values.email_code_cooldown_seconds ?? 60, '0-3600 秒', 'min="0" max="3600"')}
          ${numberField('每邮箱每日上限', 'email_code_daily_limit', values.email_code_daily_limit ?? 10, '1-1000 封', 'min="1" max="1000"')}
        </div>
        ${switchRow('smtp_use_tls', 'STARTTLS', '通常用于 587 端口', Number(values.smtp_use_tls) === 1)}
        ${switchRow('smtp_use_ssl', 'SSL 直连', '通常用于 465 端口；与 STARTTLS 二选一', Number(values.smtp_use_ssl) === 1)}
        <div class="settings-subsection">
          <h3>发送测试邮件</h3>
          <div class="toolbar" style="margin:0">
            <input class="input" id="smtp-test-email" type="email" placeholder="测试收件邮箱" aria-label="测试收件邮箱">
            <button class="btn" type="button" data-action="smtp-test">${icon('mail')}发送测试邮件</button>
          </div>
          <p class="field-hint" style="margin-top:8px">测试成功后会记录当前 SMTP 配置签名；修改任意 SMTP 字段后需要重新测试。</p>
        </div>
      </div>
      ${settingsActions('保存邮件服务')}
    </form>`;
}

function adminCaptchaHtml(data) {
  const values = (data && data.values) || {};
  const provider = String(values.captcha_provider || 'cap');
  return `
    <form data-form="auth-settings" class="card settings-section">
      <div class="card-head"><div><h2>人机验证</h2><p>请求超过频率限制时按需弹出，支持自托管 Cap 与极验 GeeTest v4</p></div>${data && data.captcha_ready ? badge('已启用且就绪', 'success') : (Number(values.captcha_enabled) === 1 ? badge('已开启 · 待完善', 'warning') : badge('未启用', ''))}</div>
      <div class="card-body">
        ${switchRow('captcha_enabled', '启用限频人机验证', '超过次数后先要求完成一次验证；验证成功会重置当前触发的频控计数，不会放开其他限制', Number(values.captcha_enabled) === 1)}
        <div class="form-grid" style="margin-top:16px">
          <div class="field">
            <label for="setting-captcha_provider">验证方式</label>
            <select class="select" id="setting-captcha_provider" name="captcha_provider">
              <option value="cap" ${provider !== 'geetest' ? 'selected' : ''}>Cap（开源自托管）</option>
              <option value="geetest" ${provider === 'geetest' ? 'selected' : ''}>极验 GeeTest v4</option>
            </select>
            <p class="field-hint">仅需配置所选方式的参数；未启用或未填完整时，超过次数会直接暂时拒绝请求</p>
          </div>
        </div>
        <div class="settings-subsection captcha-provider-panel" data-captcha-panel="cap" ${provider === 'cap' ? '' : 'hidden'}>
          <h3>Cap 自托管参数</h3>
          <div class="form-grid">
            <div class="field full"><label for="setting-cap_api_endpoint">Cap API 端点</label><input class="input" id="setting-cap_api_endpoint" name="cap_api_endpoint" value="${e(values.cap_api_endpoint || '')}" placeholder="https://cap.example.com/&lt;站点 Key&gt;/"><p class="field-hint">需包含站点 Key 并以 / 结尾，例如 capd 的 https://cap.example.com/abc123def0/；浏览器会直接请求该地址</p></div>
            <div class="field"><label for="setting-cap_secret">Secret Key</label><input class="input" id="setting-cap_secret" name="cap_secret" type="password" value="${values.cap_secret === '••••••••' ? '' : e(values.cap_secret || '')}" placeholder="${values.cap_secret === '••••••••' ? '已配置，留空保持当前值' : 'sk-...'}" autocomplete="new-password"><p class="field-hint">站点密钥，只在服务端用于 /siteverify 校验</p></div>
            <div class="field"><label for="setting-cap_widget_script">Widget 脚本地址</label><input class="input" id="setting-cap_widget_script" name="cap_widget_script" value="${e(values.cap_widget_script || '')}" placeholder="https://cdn.jsdelivr.net/npm/cap-widget@0.1.69"><p class="field-hint">默认 jsDelivr；国内访问较慢时填写自托管地址</p></div>
            <div class="field"><label for="setting-cap_wasm_url">WASM 求解器地址（可选）</label><input class="input" id="setting-cap_wasm_url" name="cap_wasm_url" value="${e(values.cap_wasm_url || 'https://cdn.jsdelivr.net/npm/@cap.js/wasm@latest/browser/cap_wasm_bg.wasm')}" placeholder="https://cdn.jsdelivr.net/npm/@cap.js/wasm@latest/browser/cap_wasm_bg.wasm"><p class="field-hint">默认使用 jsDelivr 的 @cap.js/wasm 最新版，可替换为自托管地址；清空也会回退到该默认地址</p></div>
            <div class="field"><label for="setting-cap_hashwx_url">HashWX 求解器地址（可选）</label><input class="input" id="setting-cap_hashwx_url" name="cap_hashwx_url" value="${e(values.cap_hashwx_url || 'https://cdn.jsdelivr.net/npm/@cap.js/wasm@latest/browser/hashwx.wasm')}" placeholder="https://cdn.jsdelivr.net/npm/@cap.js/wasm@latest/browser/hashwx.wasm"><p class="field-hint">默认使用 jsDelivr 的 @cap.js/wasm 最新版，可替换为自托管地址；清空也会回退到该默认地址</p></div>
          </div>
        </div>
        <div class="settings-subsection captcha-provider-panel" data-captcha-panel="geetest" ${provider === 'geetest' ? '' : 'hidden'}>
          <h3>极验 GeeTest v4 参数</h3>
          <div class="form-grid">
            <div class="field"><label for="setting-geetest_captcha_id">Captcha ID</label><input class="input" id="setting-geetest_captcha_id" name="geetest_captcha_id" value="${e(values.geetest_captcha_id || '')}" placeholder="极验后台的 Captcha ID"></div>
            <div class="field"><label for="setting-geetest_captcha_key">Captcha Key</label><input class="input" id="setting-geetest_captcha_key" name="geetest_captcha_key" type="password" value="${values.geetest_captcha_key === '••••••••' ? '' : e(values.geetest_captcha_key || '')}" placeholder="${values.geetest_captcha_key === '••••••••' ? '已配置，留空保持当前值' : '极验后台的 Captcha Key'}" autocomplete="new-password"></div>
          </div>
          <p class="field-hint">服务端会使用密钥签名后请求极验 v4 校验接口；Captcha Key 不会下发到浏览器。</p>
        </div>
        <div class="inline-note" style="margin-top:16px">${icon('shield', 14)} 触发阈值在「验证策略 → 频率限制」中配置；登录、注册、上传与取件限频都支持按需验证。验证通过仅重置当前触发频控计数。</div>
      </div>
      ${settingsActions('保存人机验证')}
    </form>`;
}

function adminGeoHtml(ip, authData) {
  const values = (authData && authData.values) || {};
  const info = ip || {};
  const v4 = info.ipv4 || {};
  const v6 = info.ipv6 || {};
  return `
    <div class="stack settings-page">
      <section class="card">
        <div class="card-head"><div><h2>地理解析</h2><p>内置 ip2region IPv4 / IPv6 双库，用于日志归属地溯源</p></div><span class="tag">${info.ready ? '双库已就绪' : (info.exists ? '部分就绪' : '缺失')}</span></div>
        <div class="card-body">
          <div class="ipdb-grid">
            <div class="ipdb-item ${v4.ready ? 'is-ready' : ''}">
              <span class="tag tag-ip mono">IPv4</span>
              <strong>${v4.ready ? '已内置' : '未就绪'}</strong>
              <small>${fmtBytes(v4.size)} · ${e(v4.source || '内置 IPv4')}</small>
            </div>
            <div class="ipdb-item ${v6.ready ? 'is-ready' : ''}">
              <span class="tag tag-ip mono">IPv6</span>
              <strong>${v6.ready ? '已内置' : '未就绪'}</strong>
              <small>${fmtBytes(v6.size)} · ${e(v6.source || '内置 IPv6')}</small>
            </div>
          </div>
          <div class="tag-row" style="margin-top:14px">
            <span class="tag">数据来源：${e(info.path || '内置 ip2region（IPv4 + IPv6）')}</span>
            <span class="tag">更新方式：每次构建自动下载并嵌入</span>
            <span class="tag">总大小：${fmtBytes(info.size)}</span>
          </div>
          <div class="inline-note" style="margin-top:14px">私有地址与保留地址会自动归类为「本地网络」或「保留地址」，不会把原始英文保留字段直接展示给用户；IPv6 地址也会正常解析。</div>
        </div>
      </section>
      <form data-form="auth-settings" class="card settings-section">
        <div class="card-head"><div><h2>记录策略</h2><p>控制访问日志是否解析并展示 IP 归属地</p></div><span class="tag">归属地</span></div>
        <div class="card-body">
          ${switchRow('ip2region_enabled', '记录 IP 归属地', '关闭后日志只记录 IP，不再展示归属地标签', Number(values.ip2region_enabled ?? 1) === 1)}
          <details class="advanced-details" style="margin-top:14px">
            <summary>高级选项（旧版本兼容）</summary>
            <div class="form-grid" style="margin-top:14px">
              <div class="field full"><label for="setting-ip2region_xdb_path">IPv4 自定义 XDB 路径（可选）</label><input class="input" id="setting-ip2region_xdb_path" name="ip2region_xdb_path" value="${e(values.ip2region_xdb_path || '')}" placeholder="留空使用内置数据库"></div>
              <div class="field full"><label for="setting-ip2region_auto_download">自动下载（原生构建已内置，通常无需开启）</label><select class="select" id="setting-ip2region_auto_download" name="ip2region_auto_download"><option value="0" ${Number(values.ip2region_auto_download) !== 1 ? 'selected' : ''}>关闭</option><option value="1" ${Number(values.ip2region_auto_download) === 1 ? 'selected' : ''}>开启</option></select></div>
            </div>
            <input type="hidden" name="ip2region_download_url" value="${e(values.ip2region_download_url || '')}">
          </details>
        </div>
        ${settingsActions('保存地理解析设置')}
      </form>
    </div>`;
}

function adminOAuthHtml(data) {
  const list = data.data || [];
  list.forEach((provider) => { state.cache.providers[provider.id] = provider; });
  return `
    <div class="card">
      <div class="card-head"><div><h2>OAuth2 / OIDC 服务商</h2><p>可对接自有 SSO，例如 Casdoor、Keycloak、Authelia</p></div>
        <button class="btn btn-primary btn-sm" type="button" data-action="provider-create">${icon('plus')}新增服务商</button></div>
      <div class="table-wrap"><table>
        <thead><tr><th>名称</th><th>标识</th><th>状态</th><th>Client ID</th><th>用户信息地址</th><th>更新时间</th><th></th></tr></thead>
        <tbody>${list.map((provider) => `<tr>
          <td class="col-truncate">${ellipsisText(provider.name, 'cell-main')}</td>
          <td class="nowrap"><span class="badge mono">${e(provider.slug)}</span></td>
          <td class="nowrap">${provider.enabled ? badge('已启用', 'success') : badge('已停用', '')}</td>
          <td>${ellipsisText(`${provider.client_id || '—'}${provider.has_client_secret ? '' : ' · 未配置密钥'}`, 'mono', '200px')}</td>
          <td>${ellipsisText(provider.userinfo_url || '—', 'cell-sub mono', '260px')}</td>
          <td class="cell-sub nowrap">${fmtDateTime(provider.updated_at)}</td>
          <td class="actions-cell"><div class="actions">
            <button class="btn btn-sm" type="button" data-action="provider-edit" data-id="${provider.id}">${icon('edit')}编辑</button>
            <button class="btn btn-sm btn-danger" type="button" data-action="provider-delete" data-id="${provider.id}" data-name="${e(provider.name)}" aria-label="删除 ${e(provider.name)}" title="删除服务商">${icon('trash')}</button>
          </div></td>
        </tr>`).join('') || `<tr><td colspan="7">${emptyBlock('还没有 OAuth 服务商', '新增后可对接自有 SSO 应用')}</td></tr>`}</tbody>
      </table></div>
    </div>
    <div class="card">
      <div class="card-head"><div><h2>接入说明</h2></div></div>
      <div class="card-body">
        <div class="inline-note">
          回调地址：<code>${e(location.origin + '/auth/oauth/callback')}</code><br>
          支持标准 OAuth2 授权码模式。用户信息接口需返回 JSON，默认读取
          <code>sub</code> / <code>email</code> / <code>name</code>，可在服务商配置中修改字段名。
          启用服务商后，还需在「验证策略」中打开 OAuth 登录 / 自动注册开关；尚未启用任何服务商时，这些开关会锁定关闭。
        </div>
      </div>
    </div>`;
}

const UPDATE_DISMISS_KEY = 'qingyu_update_dismissed_version';

function dismissedUpdateVersion() {
  if (state.updateDismissedVersion) return state.updateDismissedVersion;
  try { return localStorage.getItem(UPDATE_DISMISS_KEY) || ''; } catch (error) { return ''; }
}

function dismissUpdateNotice() {
  const version = state.updateInfo && state.updateInfo.latest_version;
  if (version) {
    state.updateDismissedVersion = String(version);
    try { localStorage.setItem(UPDATE_DISMISS_KEY, String(version)); } catch (error) { /* memory fallback still dismisses */ }
  }
  renderUpdateBanner();
}

function renderUpdateBanner() {
  const slot = document.getElementById('admin-update-banner');
  if (!slot) return;
  const info = state.updateInfo;
  if (!info || !info.update_available || !info.latest_version ||
      document.getElementById('system-update-slot') ||
      dismissedUpdateVersion() === String(info.latest_version)) {
    slot.hidden = true;
    slot.innerHTML = '';
    return;
  }
  const current = String(info.current_version || '').replace(/^v/, '');
  slot.hidden = false;
  slot.innerHTML = `<div class="update-banner" role="status">
    <span class="update-banner-icon">${icon('arrowUp', 17)}</span>
    <div class="update-banner-copy">
      <strong>有新版本可用 <span class="update-version-pill">v${e(info.latest_version)}</span></strong>
      <span>当前版本 v${e(current || '—')}${info.published_at ? ` · 发布于 ${e(fmtDateTime(info.published_at))}` : ''}${info.release_name ? ` · ${e(info.release_name)}` : ''}</span>
    </div>
    <div class="update-banner-actions">
      <a class="btn btn-sm" href="${e(info.release_url || '#')}" target="_blank" rel="noopener">${icon('external')}查看更新</a>
      <button class="icon-btn update-dismiss" type="button" data-action="dismiss-update" aria-label="关闭更新提示" title="暂时关闭">${icon('x')}</button>
    </div>
  </div>`;
}

function updateCardHtml(info) {
  const current = String((info && info.current_version) || state.systemVersion || '').replace(/^v/, '');
  const checking = !!state.updateChecking;
  let tag = badge('尚未检查', '');
  if (checking) tag = badge('检查中', 'warning');
  else if (info) tag = info.error ? badge('检查失败', 'warning') : (info.update_available ? badge('发现新版本', 'accent') : badge('已是最新', 'success'));
  let body = '';
  if (!info) {
    body = `<div class="inline-note update-card-note">${icon('refresh', 14)} ${checking ? '正在检查 GitHub 最新版本…' : '尚未检查更新，点击右上角「检查更新」获取 GitHub Release 信息。'}</div>`;
  } else {
    const latest = info.latest_version ? `v${e(info.latest_version)}` : '—';
    const checked = info.checked_at ? fmtDateTime(info.checked_at) : '—';
    body = `<div class="update-card-grid">
        <div class="update-card-item"><span>当前版本</span><strong class="mono">v${e(current || '—')}</strong></div>
        <div class="update-card-item"><span>最新版本</span><strong class="mono">${latest}</strong></div>
      </div>
      <div class="tag-row" style="margin-top:12px">
        <span class="tag">检查时间：${e(checked)}</span>
        <span class="tag">来源：${info.from_cache ? '缓存结果' : '实时检查'}</span>
        ${info.published_at ? `<span class="tag">发布时间：${e(fmtDateTime(info.published_at))}</span>` : ''}
      </div>`;
    if (info.error) {
      body += `<div class="inline-note update-card-note" style="margin-top:12px">${icon('shield', 14)} ${e(info.error)}</div>`;
    } else if (info.update_available) {
      body += `<div class="inline-note update-card-note update-card-available" style="margin-top:12px">${icon('arrowUp', 14)} 发现新版本 <strong>v${e(info.latest_version)}</strong>${info.release_name ? `（${e(info.release_name)}）` : ''}，当前版本 v${e(current || '—')}。<a href="${e(info.release_url || '#')}" target="_blank" rel="noopener">查看 GitHub Release</a></div>`;
    } else {
      body += `<div class="inline-note update-card-note" style="margin-top:12px">${icon('check', 14)} 当前版本已是最新。</div>`;
    }
  }
  return `<section class="card settings-section update-card">
    <div class="card-head"><div><h2>版本更新</h2><p>检测 GitHub 仓库 qingyu-org/Share 的最新发布版本，仅在后台提示，不自动升级</p></div>
      <div class="card-head-actions">${tag}<button class="btn btn-sm" type="button" data-action="check-update" ${checking ? 'disabled' : ''}>${icon('refresh')}${checking ? '检查中…' : '检查更新'}</button></div></div>
    <div class="card-body">${body}</div>
  </section>`;
}

function renderUpdateCard() {
  const slot = document.getElementById('system-update-slot');
  if (!slot) return;
  slot.innerHTML = updateCardHtml(state.updateInfo);
}

async function loadUpdateNotice(force = false) {
  if (!state.me || !state.me.is_admin) return null;
  const now = Date.now();
  if (!force && state.updateInfo && now - state.updateFetchedAt < 5 * 60 * 1000) {
    renderUpdateBanner();
    renderUpdateCard();
    return state.updateInfo;
  }
  if (state.updatePromise && !force) return state.updatePromise;
  const promise = (async () => {
    state.updateChecking = true;
    renderUpdateCard();
    try {
      const info = await api(`/admin/update-check${force ? '?refresh=1' : ''}`, { skipAuthRedirect: true });
      state.updateInfo = info;
      state.updateFetchedAt = Date.now();
      return info;
    } catch (error) {
      if (force) throw error;
      return null;
    } finally {
      state.updateChecking = false;
      state.updatePromise = null;
      renderUpdateBanner();
      renderUpdateCard();
    }
  })();
  state.updatePromise = promise;
  return promise;
}

function fmtUptime(seconds) {
  let value = Math.max(0, Math.floor(Number(seconds || 0)));
  const days = Math.floor(value / 86400); value %= 86400;
  const hours = Math.floor(value / 3600); value %= 3600;
  const minutes = Math.floor(value / 60);
  if (days > 0) return `${days} 天 ${hours} 小时`;
  if (hours > 0) return `${hours} 小时 ${minutes} 分钟`;
  return `${minutes} 分钟`;
}

function adminSystemOverviewHtml(status, authData) {
  const info = status || {};
  const storage = info.storage || {};
  const geo = info.ip2region || {};
  const cap = info.captcha || {};
  const redis = info.redis || {};
  const cleanup = info.log_cleanup || {};
  const values = (authData && authData.values) || {};
  const envKeys = Array.isArray(redis.env_keys) ? redis.env_keys : [];
  const v4 = geo.ipv4 || {};
  const v6 = geo.ipv6 || {};
  const redisMode = !redis.enabled ? '未启用' : (redis.connected ? '已连接' : (redis.mode === 'connecting' ? '正在连接' : (redis.configured ? '连接失败 · 降级单机内存' : '配置不完整')));
  const redisTone = redis.connected ? 'success' : (redis.enabled ? 'warning' : '');
  const redisUrlPlaceholder = values.redis_url === '••••••••' ? '已配置，留空保持当前地址' : 'redis://:password@127.0.0.1:6379/0';
  const envDisabled = (key) => envKeys.includes(key) ? 'disabled' : '';
  state.systemVersion = String(info.version || '').replace(/^v/, '');
  return `
    <div class="stack settings-page">
      <div class="stat-grid system-stats">
        ${statCard('程序版本', 'v' + String(info.version || '').replace(/^v/, ''), `Go ${info.go_version || '—'}`, true, 'server')}
        ${statCard('运行时长', fmtUptime(info.uptime_seconds), `启动于 ${info.started_at ? fmtDateTime(info.started_at) : '—'}`, false, 'clock')}
        ${statCard('SQLite 数据库', fmtBytes(info.sqlite_size), info.sqlite_file || 'filecodebox.db', false, 'drive')}
        ${statCard('Redis 缓存', redisMode, redis.connected ? `延迟 ${Number(redis.latency_ms || 0)} ms` : (redis.mode === 'connecting' ? '后台探测中 · 暂用单机内存' : (redis.enabled ? '自动回落单机内存' : '单机内存模式')), false, 'gauge')}
      </div>

      <div id="system-update-slot">${updateCardHtml(state.updateInfo)}</div>

      <div class="system-grid">
        <section class="card">
          <div class="card-head"><div><h2>运行环境</h2><p>当前进程与数据库信息</p></div><span class="tag">运行信息</span></div>
          <div class="card-body">
            <dl class="kv">
              <dt>程序版本</dt><dd>v${e(String(info.version || '').replace(/^v/, ''))}</dd>
              <dt>Go 版本</dt><dd class="mono">${e(info.go_version || '—')}</dd>
              <dt>平台 / 架构</dt><dd class="mono">${e(info.os || '—')} / ${e(info.arch || '—')}</dd>
              <dt>时区</dt><dd>${e(info.timezone || '—')}</dd>
              <dt>启动时间</dt><dd>${info.started_at ? fmtDateTime(info.started_at) : '—'}</dd>
              <dt>数据库文件</dt><dd>${e(info.sqlite_file || '—')}</dd>
              <dt>文件大小</dt><dd>${fmtBytes(info.sqlite_size)}</dd>
            </dl>
          </div>
        </section>

        <section class="card">
          <div class="card-head"><div><h2>组件状态</h2><p>存储、地理解析、人机验证与日志清理</p></div><span class="tag">${info.ip2region && info.ip2region.ready ? '核心就绪' : '部分组件待完善'}</span></div>
          <div class="card-body">
            <div class="status-grid">
              ${overviewStatus('存储后端', storage.backend || 'local', 'accent')}
              ${overviewStatus('IPv4 地理解析', v4.ready ? '已内置' : '未就绪', v4.ready ? 'ok' : 'warn')}
              ${overviewStatus('IPv6 地理解析', v6.ready ? '已内置' : '未就绪', v6.ready ? 'ok' : 'warn')}
              ${overviewStatus('人机验证', cap.ready ? (cap.provider === 'geetest' ? '极验就绪' : 'Cap 就绪') : (cap.enabled ? '配置不完整' : '未启用'), cap.ready ? 'ok' : '')}
              ${overviewStatus('Redis 状态', redisMode, redisTone)}
              ${overviewStatus('日志保留', `${cleanup.retention_days || 90} 天`, '')}
            </div>
            <div class="tag-row" style="margin-top:14px">
              <span class="tag">存储占用 ${fmtBytes(storage.used)}</span>
              <span class="tag">分享 ${Number(storage.files_total || 0)} 条</span>
              <span class="tag">用户 ${Number(storage.users_total || 0)}（${Number(storage.users_active || 0)} 正常）</span>
              <span class="tag">地理解析库 ${fmtBytes(geo.size)}</span>
            </div>
            ${(info.tasks || []).length ? `<div class="tag-row task-tags" style="margin-top:12px">${info.tasks.map((task) => `<span class="tag">${e(task.name || '任务')} · ${Math.round(Number(task.interval_seconds || 0) / 60) || 1} 分钟</span>`).join('')}</div>` : ''}
          </div>
        </section>
      </div>

      <div class="system-grid system-grid-secondary">
        <section class="card">
          <div class="card-head"><div><h2>日志清理</h2><p>默认保留 90 天，超期日志由后台任务自动分批清理</p></div><span class="tag">保留 ${Number(cleanup.retention_days || 90)} 天</span></div>
          <div class="card-body">
            <dl class="kv">
              <dt>保留天数</dt><dd>${Number(cleanup.retention_days || 90)} 天</dd>
              <dt>最近清理</dt><dd>${cleanup.last_cleanup_at ? fmtDateTime(cleanup.last_cleanup_at) : '尚未执行'}</dd>
              <dt>上次清理条数</dt><dd>${Number(cleanup.last_cleanup_count || 0)} 条</dd>
              <dt>下次清理</dt><dd>${cleanup.next_cleanup_at ? fmtDateTime(cleanup.next_cleanup_at) : '—'}</dd>
            </dl>
            <p class="field-hint" style="margin-top:12px">保留天数可在「保存策略」页面调整，保存后会立即执行一次清理。</p>
          </div>
        </section>

        <section class="card redis-card">
          <div class="card-head"><div><h2>Redis 缓存</h2><p>可选加速层：用于分布式限流与公开配置缓存；未启用或连接失败时自动回落单机内存</p></div>${badge(redisMode, redisTone)}</div>
          <div class="card-body">
            ${envKeys.length ? `<div class="alert alert-info" style="margin-bottom:14px">部分 Redis 参数由部署环境变量接管（${e(envKeys.join(', '))}），后台修改不会覆盖环境变量。</div>` : ''}
            ${redis.enabled && redis.degraded && redis.last_error ? `<div class="alert" style="margin-bottom:14px">Redis 当前不可用：${e(redis.last_error)}。登录、上传、下载与验证码已自动降级，不影响正常使用。</div>` : ''}
            <div class="tag-row" style="margin-bottom:14px">
              <span class="tag ${redis.connected ? 'tag-success' : ''}">模式：${e(redisMode)}</span>
              ${redis.endpoint ? `<span class="tag mono">${e(redis.endpoint)}</span>` : ''}
              ${redis.prefix ? `<span class="tag mono">前缀 ${e(redis.prefix)}</span>` : ''}
              ${redis.connected ? `<span class="tag">延迟 ${Number(redis.latency_ms || 0)} ms</span>` : ''}
              ${redis.last_check_at ? `<span class="tag">检查于 ${fmtDateTime(redis.last_check_at)}</span>` : ''}
            </div>
            <form data-form="auth-settings">
              ${switchRow('redis_enabled', '启用 Redis 对接', '关闭后使用进程内限流与无缓存模式，适合单实例部署', Number(values.redis_enabled) === 1, envDisabled('redis_enabled'))}
              <div class="form-grid" style="margin-top:14px">
                <div class="field full"><label for="setting-redis_url">Redis 连接地址</label><input class="input" id="setting-redis_url" name="redis_url" type="password" value="" placeholder="${e(redisUrlPlaceholder)}" autocomplete="new-password" ${envDisabled('redis_url')}><p class="field-hint">支持 redis:// 与 rediss://，可包含用户名密码与数据库编号；后台不会回显明文，留空保持当前值</p></div>
                <div class="field"><label for="setting-redis_prefix">键前缀</label><input class="input mono" id="setting-redis_prefix" name="redis_prefix" value="${e(values.redis_prefix || 'qingyu:share:')}" placeholder="qingyu:share:" ${envDisabled('redis_prefix')}><p class="field-hint">所有限流与缓存键统一复用此前缀</p></div>
                <div class="field"><label for="setting-redis_timeout_seconds">连接超时（秒）</label><input class="input" id="setting-redis_timeout_seconds" name="redis_timeout_seconds" type="number" min="1" max="30" value="${Number(values.redis_timeout_seconds || 2)}" ${envDisabled('redis_timeout_seconds')}><p class="field-hint">连接与健康检查超时，1-30 秒；业务调用最多等待 1 秒即回落内存</p></div>
              </div>
              <div class="form-actions"><button class="btn btn-primary" type="submit">${icon('check')}保存 Redis 设置</button></div>
            </form>
          </div>
        </section>
      </div>
    </div>`;
}

function adminLogPolicyHtml(status) {
  const cleanup = (status && status.log_cleanup) || {};
  return `
    <div class="stack settings-page">
      <form data-form="auth-settings" class="card audit-policy-card">
        <div class="card-head"><div><h2>日志保留策略</h2><p>系统日志、存取日志与用户操作日志均按此周期自动分批清理，避免数据库无限增长</p></div><span class="tag">当前 ${Number(cleanup.retention_days || 90)} 天</span></div>
        <div class="card-body">
          <div class="audit-policy-row">
            <div class="field">
              <label for="setting-log_retention_days">日志保留天数</label>
              <input class="input" id="setting-log_retention_days" type="number" name="log_retention_days" min="1" max="3650" value="${Number(cleanup.retention_days || 90)}">
              <p class="field-hint">默认 90 天，范围 1-3650 天；保存后会立即按新周期清理一次旧日志</p>
            </div>
            <div class="tag-row audit-cleanup-tags">
              <span class="tag">最近清理：${cleanup.last_cleanup_at ? fmtDateTime(cleanup.last_cleanup_at) : '尚未执行'}</span>
              <span class="tag">上次清理：${Number(cleanup.last_cleanup_count || 0)} 条</span>
              <span class="tag">下次清理：${cleanup.next_cleanup_at ? fmtDateTime(cleanup.next_cleanup_at) : '—'}</span>
            </div>
            <button class="btn btn-primary" type="submit">${icon('check')}保存保留策略</button>
          </div>
        </div>
      </form>
      <div class="inline-note">${icon('clock', 14)} 日志清理只删除超过保留期的审计与操作记录，不会删除仍在有效期内的文件或用户账号。</div>
    </div>`;
}

function adminAuditHtml(data) {
  const list = listState('admin/logs', {});
  return `
    <div class="stack settings-page">
      <div class="card">
        <div class="card-head"><div><h2>系统日志</h2><p>共 ${Number(data.total || 0)} 条 · 上传、下载、登录、取件与管理操作都会记录</p></div><span class="tag">不可修改</span></div>
        <div class="card-body" style="padding-bottom:0">
          <form class="toolbar audit-toolbar" data-filter="admin/logs">
            <select class="select" name="kind" aria-label="按日志类型筛选">
              <option value="" ${!list.kind ? 'selected' : ''}>全部类型</option>
              <option value="upload" ${list.kind === 'upload' ? 'selected' : ''}>上传</option>
              <option value="download" ${list.kind === 'download' ? 'selected' : ''}>下载</option>
              <option value="login" ${list.kind === 'login' ? 'selected' : ''}>登录</option>
              <option value="register" ${list.kind === 'register' ? 'selected' : ''}>注册</option>
              <option value="password_reset" ${list.kind === 'password_reset' ? 'selected' : ''}>重置密码</option>
              <option value="file_delete" ${list.kind === 'file_delete' ? 'selected' : ''}>删除文件</option>
              <option value="file_renew" ${list.kind === 'file_renew' ? 'selected' : ''}>分享续期</option>
              <option value="ip_blacklist" ${list.kind === 'ip_blacklist' ? 'selected' : ''}>IP 拉黑</option>
              <option value="admin" ${list.kind === 'admin' ? 'selected' : ''}>管理操作</option>
            </select>
            <select class="select" name="status" aria-label="按状态筛选">
              <option value="" ${!list.status ? 'selected' : ''}>全部状态</option>
              <option value="ok" ${list.status === 'ok' ? 'selected' : ''}>成功</option>
              <option value="fail" ${list.status === 'fail' ? 'selected' : ''}>失败</option>
            </select>
            <input class="input" name="keyword" value="${e(list.keyword || '')}" placeholder="用户 / 文件 / 口令 / 详情" aria-label="搜索用户、文件、口令或详情">
            <input class="input" name="ip" value="${e(list.ip || '')}" placeholder="IP" aria-label="按 IP 筛选">
            <input class="input" name="region" value="${e(list.region || '')}" placeholder="归属地" aria-label="按归属地筛选">
            <input class="input" type="date" name="date_from" value="${e(list.date_from || '')}" title="开始日期" aria-label="开始日期">
            <input class="input" type="date" name="date_to" value="${e(list.date_to || '')}" title="结束日期" aria-label="结束日期">
            <button class="btn" type="submit">${icon('search')}筛选</button>
          </form>
        </div>
        <div class="table-wrap"><table>
          <thead><tr><th>时间</th><th>类型</th><th>操作者</th><th>对象 / 详情</th><th>大小</th><th>IP / 归属地</th><th>结果</th></tr></thead>
          <tbody>${logRows(data.data || [])}</tbody>
        </table></div>
        ${pager(data, 'admin/logs')}
      </div>
    </div>`;
}

function accessLogRows(rows) {
  if (!rows || !rows.length) return `<tr><td colspan="8">${emptyBlock('暂无存取记录', '用户上传或取件后会出现在这里')}</td></tr>`;
  return rows.map((row) => {
    let action = '<span class="cell-sub">—</span>';
    let fileState = '';
    if (row.file_tracked && row.file_exists && row.file_active && row.file_id) {
      fileState = '<span class="cell-sub">文件有效</span>';
      action = `<a class="btn btn-sm" href="/admin/access-logs/download?id=${Number(row.file_id)}" target="_blank" rel="noopener" title="快捷下载当前文件（点击时会重新校验文件状态）">${icon('download')}${row.is_text ? '查看' : '下载'}</a>`;
    } else if (row.file_tracked && row.file_exists) {
      fileState = '<span class="cell-sub">已过期或次数用尽</span>';
      action = `<button class="btn btn-sm" type="button" disabled title="文件已过期、取件次数已用尽或已超过存储硬上限">${icon('download')}下载</button>`;
    } else if (row.file_tracked) {
      fileState = '<span class="cell-sub">文件已删除</span>';
      action = `<button class="btn btn-sm" type="button" disabled title="文件已不存在">${icon('download')}下载</button>`;
    } else if (row.file_code) {
      fileState = '<span class="cell-sub">历史记录 · 未关联文件</span>';
      action = `<button class="btn btn-sm" type="button" disabled title="历史日志未记录文件 ID，无法确认当前文件，不提供快捷下载">${icon('download')}下载</button>`;
    }
    return `<tr>
      <td class="cell-sub nowrap">${fmtDateTime(row.created_at)}</td>
      <td class="nowrap">${kindBadge(row.kind)}</td>
      <td class="nowrap">${ellipsisText(row.username || '游客', '', '140px')}</td>
      <td class="col-truncate">${fileCell(row.file_name || row.detail || '—', row.file_code || '')}${fileState}</td>
      <td class="nowrap">${row.file_size ? fmtBytes(row.file_size) : '—'}</td>
      <td class="nowrap">${ipRegionCell(row.ip, row.region)}</td>
      <td class="nowrap">${row.status === 'ok' ? badge('成功', 'success') : badge('失败', 'danger')}</td>
      <td class="actions-cell">${action}</td>
    </tr>`;
  }).join('');
}

function adminAccessLogsHtml(data) {
  const list = listState('admin/access-logs', {});
  return `
    <div class="stack settings-page">
      <div class="card">
        <div class="card-head"><div><h2>存取记录</h2><p>共 ${Number(data.total || 0)} 条 · 仅展示存储（上传）与取件（下载）记录，文件仍有效时提供快捷下载</p></div><span class="tag">只读记录</span></div>
        <div class="card-body" style="padding-bottom:0">
          <form class="toolbar audit-toolbar" data-filter="admin/access-logs">
            <select class="select" name="kind" aria-label="按存取类型筛选">
              <option value="" ${!list.kind ? 'selected' : ''}>全部存取</option>
              <option value="upload" ${list.kind === 'upload' ? 'selected' : ''}>存储（上传）</option>
              <option value="download" ${list.kind === 'download' ? 'selected' : ''}>取件（下载）</option>
            </select>
            <select class="select" name="status" aria-label="按状态筛选">
              <option value="" ${!list.status ? 'selected' : ''}>全部状态</option>
              <option value="ok" ${list.status === 'ok' ? 'selected' : ''}>成功</option>
              <option value="fail" ${list.status === 'fail' ? 'selected' : ''}>失败</option>
            </select>
            <input class="input" name="keyword" value="${e(list.keyword || '')}" placeholder="用户 / 文件 / 口令 / 详情" aria-label="搜索用户、文件、口令或详情">
            <input class="input" name="ip" value="${e(list.ip || '')}" placeholder="IP" aria-label="按 IP 筛选">
            <input class="input" name="region" value="${e(list.region || '')}" placeholder="归属地" aria-label="按归属地筛选">
            <input class="input" type="date" name="date_from" value="${e(list.date_from || '')}" title="开始日期" aria-label="开始日期">
            <input class="input" type="date" name="date_to" value="${e(list.date_to || '')}" title="结束日期" aria-label="结束日期">
            <button class="btn" type="submit">${icon('search')}筛选</button>
          </form>
        </div>
        <div class="table-wrap"><table>
          <thead><tr><th>时间</th><th>类型</th><th>操作者</th><th>文件</th><th>大小</th><th>IP / 归属地</th><th>结果</th><th>快捷操作</th></tr></thead>
          <tbody>${accessLogRows(data.data || [])}</tbody>
        </table></div>
        ${pager(data, 'admin/access-logs')}
      </div>
    </div>`;
}

/* ------------------------------ 事件 ------------------------------ */

function closeSidebar() {
  const sidebar = document.getElementById('sidebar');
  const overlay = document.querySelector('.sidebar-overlay');
  const toggle = document.getElementById('sidebar-toggle');
  if (sidebar) sidebar.classList.remove('open');
  if (overlay) overlay.hidden = true;
  if (toggle) toggle.setAttribute('aria-expanded', 'false');
  document.body.classList.remove('sidebar-open');
}

function onKeyDown(event) {
  if (event.key === 'Escape' && modalRoot.innerHTML) {
    closeModal();
    return;
  }
  if (event.key === 'Escape') {
    const sidebar = document.getElementById('sidebar');
    if (sidebar && sidebar.classList.contains('open')) closeSidebar();
    return;
  }
  if (event.key === 'Tab' && modalRoot.innerHTML) {
    const dialog = modalRoot.querySelector('.modal');
    if (!dialog) return;
    const focusable = Array.from(dialog.querySelectorAll(
      'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])',
    )).filter((node) => !node.hidden && node.offsetParent !== null);
    if (!focusable.length) {
      event.preventDefault();
      dialog.focus();
      return;
    }
    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    if (event.shiftKey && (document.activeElement === first || document.activeElement === dialog)) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  }
}

function openSidebar() {
  const sidebar = document.getElementById('sidebar');
  const overlay = document.querySelector('.sidebar-overlay');
  const toggle = document.getElementById('sidebar-toggle');
  if (sidebar) sidebar.classList.add('open');
  if (overlay) overlay.hidden = false;
  if (toggle) toggle.setAttribute('aria-expanded', 'true');
  document.body.classList.add('sidebar-open');
  const firstNav = sidebar && sidebar.querySelector('[data-nav]');
  if (firstNav && typeof firstNav.focus === 'function') firstNav.focus();
}

async function onClick(event) {
  const nav = event.target.closest('[data-nav]');
  if (nav) {
    closeSidebar();
    navigate(nav.dataset.nav);
    return;
  }
  const modeButton = event.target.closest('[data-mode]');
  if (modeButton) {
    closeSidebar();
    const targetMode = modeButton.dataset.mode;
    navigate((state.modeRoutes && state.modeRoutes[targetMode]) || `${targetMode}/overview`);
    return;
  }
  const closeButton = event.target.closest('[data-close-modal]');
  if (closeButton) {
    closeModal();
    return;
  }
  if (event.target.matches('[data-modal-backdrop]')) {
    closeModal();
    return;
  }
  const actionEl = event.target.closest('[data-action]');
  if (!actionEl) return;
  if (actionEl.tagName === 'BUTTON') event.preventDefault();
  const action = actionEl.dataset.action;
  try {
    await runAction(action, actionEl);
  } catch (error) {
    if (error && error.status === 401) return;
    handleActionError(error);
  }
}

async function runAction(action, el) {
  if (action === 'open-sidebar') return openSidebar();
  if (action === 'close-sidebar') return closeSidebar();
  if (action === 'back-site') return goHome();
  if (action === 'logout') {
    try { await api('/auth/logout', { method: 'POST' }); } catch (error) { /* 无状态退出 */ }
    clearSession();
    rememberNextRoute('');
    state.loginNotice = '';
    state.loginNoticeInfo = false;
    toast('已退出登录');
    navigate('login', { replace: true });
    return;
  }
  if (action === 'logout-all') {
    if (!window.confirm('确定退出全部设备？所有登录会话都会立即失效，需要重新登录。')) return;
    await api('/user/logout-all', { method: 'POST' });
    clearSession();
    rememberNextRoute('');
    state.loginNotice = '已退出全部设备，请重新登录';
    state.loginNoticeInfo = true;
    toast('已退出全部设备');
    navigate('login', { replace: true });
    return;
  }
  if (action === 'toggle-theme') {
    toggleConsoleTheme();
    return;
  }
  if (action === 'reload') {
    renderRoute();
    return;
  }
  if (action === 'scroll-to') {
    const target = document.getElementById(el.dataset.target || '');
    if (target && typeof target.scrollIntoView === 'function') {
      target.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
    return;
  }
  if (action === 'go-login') {
    closeModal();
    navigate('login');
    return;
  }
  if (action === 'go-setup-password') {
    closeModal();
    navigate('setup-password');
    return;
  }
  if (action === 'copy') {
    const value = el.dataset.value || '';
    try {
      await navigator.clipboard.writeText(value);
      toast('口令已复制', 'success');
    } catch (error) {
      window.prompt('复制口令', value);
    }
    return;
  }
  if (action === 'oauth-start') {
    const mode = el.dataset.mode === 'register' ? 'register' : 'login';
    location.href = `/auth/oauth/${encodeURIComponent(el.dataset.slug)}/start?mode=${mode}`;
    return;
  }
  if (action === 'bind-oauth') {
    location.href = `/auth/oauth/${encodeURIComponent(el.dataset.slug)}/start?mode=bind`;
    return;
  }
  if (action === 'send-code') {
    await sendEmailCode(el);
    return;
  }
  if (action === 'renew-my-file') {
    openFileRenewModal(el.dataset.id, el.dataset.name || '', el.dataset.defaultDays || 7, el.dataset.max || '');
    return;
  }
  if (action === 'rename-my-file') {
    openRenameFileModal(el.dataset.id, el.dataset.name || '');
    return;
  }
  if (action === 'unbind-oauth') {
    if (!window.confirm('确定解绑该第三方登录方式？')) return;
    await api(`/user/oauth-accounts/${el.dataset.provider}`, { method: 'DELETE' });
    toast('已解绑', 'success');
    renderRoute();
    return;
  }
  if (action === 'delete-my-file') {
    if (!window.confirm(`确定删除「${el.dataset.name || '该文件'}」？删除后口令立即失效。`)) return;
    await api(`/user/files/${el.dataset.id}`, { method: 'DELETE' });
    toast('已删除', 'success');
    renderRoute();
    return;
  }
  if (action === 'blacklist-add') {
    openBlacklistModal();
    return;
  }
  if (action === 'blacklist-delete') {
    if (!window.confirm(`确定移除黑名单「${el.dataset.ip || '该规则'}」？`)) return;
    await api(`/admin/ip-blacklist/${el.dataset.id}`, { method: 'DELETE' });
    toast('已移除黑名单', 'success');
    renderRoute();
    return;
  }
  if (action === 'page') {
    const list = state.lists[el.dataset.list];
    if (list) list.page = Math.max(1, Number(el.dataset.page || 1));
    renderRoute();
    return;
  }
  if (action === 'set-kind') {
    const list = state.lists[el.dataset.list];
    if (list) {
      list.kind = el.dataset.kind;
      list.page = 1;
    }
    renderRoute();
    return;
  }
  if (action === 'upload-tab') {
    state.uploadTab = el.dataset.tab === 'text' ? 'text' : 'file';
    renderRoute();
    return;
  }
  if (action === 'cancel-chunk-upload') {
    await cancelChunkUpload();
    return;
  }
  if (action === 'resume-chunk-upload') {
    await resumeChunkUpload();
    return;
  }
  if (action === 'admin-file-download') {
    const id = Number(el.dataset.id);
    const isText = el.dataset.text === '1';
    let filename = el.dataset.name || `share-${id}`;
    if (isText && !/\.[a-z0-9]{1,8}$/i.test(filename)) filename += '.txt';
    const response = await fetch(`/admin/access-logs/download?id=${encodeURIComponent(id)}`, { credentials: 'same-origin' });
    if (response.status === 401) {
      clearSession();
      navigate('login', { replace: true });
      return;
    }
    if (!response.ok) {
      let message = '下载失败';
      try {
        const payload = await response.json();
        const detail = payload && payload.detail;
        if (typeof detail === 'string' && detail) message = detail;
        else if (detail && typeof detail === 'object') message = detail.message || detail.msg || message;
      } catch (error) { /* 使用默认提示 */ }
      throw new ApiError(message, response.status);
    }
    let blob;
    if (isText) {
      const payload = await response.json();
      blob = new Blob([String(payload && payload.detail != null ? payload.detail : '')], { type: 'text/plain;charset=utf-8' });
    } else {
      blob = await response.blob();
    }
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    toast('已开始下载（不计入取件次数）', 'success');
    return;
  }
  if (action === 'admin-file-delete') {
    if (!window.confirm(`确定删除「${el.dataset.name || '该文件'}」？`)) return;
    await api('/admin/file/delete', { method: 'DELETE', body: { id: Number(el.dataset.id) } });
    toast('已删除', 'success');
    renderRoute();
    return;
  }
  if (action === 'user-create') {
    openUserModal(null);
    return;
  }
  if (action === 'user-edit') {
    openUserModal(state.cache.users[el.dataset.id] || null);
    return;
  }
  if (action === 'user-reset') {
    openResetModal(el.dataset.id, el.dataset.name || '');
    return;
  }
  if (action === 'user-unlock') {
    await api(`/admin/users/${el.dataset.id}/unlock`, { method: 'POST' });
    toast('已解除登录锁定', 'success');
    renderRoute();
    return;
  }
  if (action === 'user-force-logout') {
    if (!window.confirm(`确定强制「${el.dataset.name}」下线？`)) return;
    await api(`/admin/users/${el.dataset.id}/logout`, { method: 'POST' });
    toast('已强制下线', 'success');
    return;
  }
  if (action === 'user-delete') {
    if (!window.confirm(`确定删除用户「${el.dataset.name}」？其分享会转为游客归属，操作不可恢复。`)) return;
    await api(`/admin/users/${el.dataset.id}`, { method: 'DELETE' });
    toast('用户已删除', 'success');
    renderRoute();
    return;
  }
  if (action === 'provider-create') {
    openProviderModal(null);
    return;
  }
  if (action === 'provider-edit') {
    openProviderModal(state.cache.providers[el.dataset.id] || null);
    return;
  }
  if (action === 'provider-delete') {
    if (!window.confirm(`确定删除 OAuth 服务商「${el.dataset.name}」？已绑定的第三方账号会一并移除。`)) return;
    await api(`/admin/oauth-providers/${el.dataset.id}`, { method: 'DELETE' });
    toast('已删除', 'success');
    renderRoute();
    return;
  }
  if (action === 'dismiss-update') {
    dismissUpdateNotice();
    return;
  }
  if (action === 'check-update') {
    try {
      const info = await loadUpdateNotice(true);
      if (info && info.error) toast(info.error, 'error');
      else if (info && info.update_available) toast(`发现新版本 v${info.latest_version}`, 'success');
      else toast('当前版本已是最新', 'success');
    } catch (error) {
      renderUpdateCard();
      if (error && error.status === 401) toast('登录状态已失效，请重新登录后再检查更新', 'error');
      else toast(errorMessage(error) || '检查更新失败', 'error');
    }
    return;
  }
  if (action === 'smtp-test') {
    const email = document.getElementById('smtp-test-email');
    const value = email ? email.value.trim() : '';
    if (!value) throw new Error('请先填写测试收件邮箱');
    await api('/admin/smtp/test', { method: 'POST', body: { email: value } });
    toast('测试邮件已发送，SMTP 验证通过', 'success');
    renderRoute();
    return;
  }
  if (action === 'ip2region-update') {
    el.disabled = true;
    const original = el.innerHTML;
    el.innerHTML = '<span class="spinner"></span> 下载中...';
    try {
      const result = await api('/admin/ip2region/update', { method: 'POST' });
      toast(`IP 库已更新（${fmtBytes(result.size)}）`, 'success');
      renderRoute();
    } finally {
      el.disabled = false;
      el.innerHTML = original;
    }
    return;
  }
}

async function sendEmailCode(button) {
  const field = document.getElementById(button.dataset.emailField);
  const email = field ? field.value.trim() : '';
  if (!email) throw new Error('请先填写邮箱');
  button.disabled = true;
  const original = button.textContent;
  try {
    const result = await api('/auth/email-code', {
      method: 'POST',
      body: { email, purpose: button.dataset.purpose || 'register' },
      auth: false,
    });
    toast('验证码已发送，请查收邮件', 'success');
    let seconds = Number(result.cooldown || 60);
    button.textContent = `${seconds}s`;
    const timer = setInterval(() => {
      seconds -= 1;
      if (seconds <= 0) {
        clearInterval(timer);
        button.disabled = false;
        button.textContent = original;
      } else {
        button.textContent = `${seconds}s`;
      }
    }, 1000);
  } catch (error) {
    button.disabled = false;
    button.textContent = original;
    throw error;
  }
}

function syncCaptchaProviderPanels(form) {
  if (!form) return;
  const select = form.querySelector('select[name="captcha_provider"]');
  if (!select) return;
  const provider = select.value === 'geetest' ? 'geetest' : 'cap';
  form.querySelectorAll('[data-captcha-panel]').forEach((panel) => {
    panel.hidden = panel.dataset.captchaPanel !== provider;
  });
}

function syncStoragePanels(form) {
  if (!form) return;
  const select = form.querySelector('select[name="file_storage"]');
  if (!select) return;
  const type = select.value;
  form.querySelectorAll('[data-storage-panel]').forEach((panel) => {
    panel.hidden = panel.dataset.storagePanel !== type;
  });
}

/* 验证策略页的依赖开关：SMTP 未验证时锁定邮箱登录方式，未启用 OAuth
 * 服务商时锁定 OAuth 开关；注册总开关和密码登录随其它开关实时联动。 */
function syncAuthSwitchLocks(root) {
  if (!root || typeof root.querySelector !== 'function') return;
  const form = root.matches && root.matches('form[data-form="auth-settings"]')
    ? root
    : root.querySelector('form[data-form="auth-settings"][data-oauth-ready]');
  if (!form) return;
  const smtpVerified = form.dataset.smtpVerified === '1';
  const smtpConfigured = form.dataset.smtpConfigured === '1';
  const oauthReady = form.dataset.oauthReady === '1';
  const box = (name) => form.querySelector(`input[type="checkbox"][name="${name}"]`);
  const setSwitch = (input, locked, hint, forceChecked) => {
    if (!input) return;
    const row = input.closest('.switch-row');
    input.disabled = !!locked;
    if (row) {
      row.classList.toggle('is-locked', !!locked);
      const note = row.querySelector('.switch-lock-hint');
      if (note) {
        const text = hint || '';
        note.textContent = text;
        note.hidden = !text;
      }
      if (hint) row.title = hint;
      else row.removeAttribute('title');
    }
    if (typeof forceChecked === 'boolean') input.checked = forceChecked;
  };
  const emailHint = smtpVerified ? '' : (smtpConfigured
    ? 'SMTP 尚未测试成功，请先前往「邮件服务」发送测试邮件并确认成功'
    : '请先前往「邮件服务」配置 SMTP 并通过测试');
  const oauthHint = oauthReady ? '' : '请先前往「三方接入」启用至少一个 OAuth 服务商';
  const oauthLogin = box('oauth_login_enabled');
  const oauthRegister = box('oauth_register_enabled');
  const oauthAutoLink = box('oauth_auto_link_email');
  const emailRegister = box('email_register_verify');
  const emailLogin = box('email_login_enabled');
  const emailCodeLogin = box('email_code_login_enabled');
  const register = box('register_enabled');
  const passwordLogin = box('password_login_enabled');
  if (!oauthLogin || !emailRegister || !register || !passwordLogin) return;
  for (const input of [oauthLogin, oauthRegister, oauthAutoLink]) {
    setSwitch(input, !oauthReady, oauthHint, oauthReady ? undefined : false);
  }
  for (const input of [emailRegister, emailLogin, emailCodeLogin]) {
    setSwitch(input, !smtpVerified, emailHint, smtpVerified ? undefined : false);
  }
  const canRegister = (smtpVerified && emailRegister.checked) || (oauthReady && !!oauthRegister && oauthRegister.checked);
  setSwitch(register, !canRegister, canRegister ? '' : '需先开启「邮箱注册（SMTP 已验证）」或「OAuth 自动注册（已启用服务商）」', canRegister ? undefined : false);
  const otherLogin = (smtpVerified && !!emailCodeLogin && emailCodeLogin.checked) || (oauthReady && oauthLogin.checked);
  if (!otherLogin) {
    if (passwordLogin.dataset.passwordArmed === '1' && passwordLogin.checked) {
      setSwitch(passwordLogin, true, '至少保留一种登录方式：请先开启「邮箱验证码登录」或「OAuth 登录」', true);
    } else if (!passwordLogin.checked) {
      setSwitch(passwordLogin, false, '当前没有可用的普通用户登录方式，请开启密码登录或配置其他登录方式', false);
    } else {
      setSwitch(passwordLogin, false, '', undefined);
    }
  } else {
    setSwitch(passwordLogin, false, '', undefined);
  }
}

async function onChange(event) {
  const input = event.target;
  if (input.type === 'checkbox' && input.closest('form[data-form="auth-settings"]')) {
    syncAuthSwitchLocks(input.closest('form'));
  }
  // STARTTLS 与 SSL 直连互斥：开启其中一个时自动关闭另一个。
  if (input.type === 'checkbox' && input.name === 'smtp_use_tls' && input.checked) {
    const ssl = input.closest('form') && input.closest('form').querySelector('input[name="smtp_use_ssl"]');
    if (ssl) ssl.checked = false;
  }
  if (input.type === 'checkbox' && input.name === 'smtp_use_ssl' && input.checked) {
    const tls = input.closest('form') && input.closest('form').querySelector('input[name="smtp_use_tls"]');
    if (tls) tls.checked = false;
  }
  if (input.name === 'captcha_provider') {
    syncCaptchaProviderPanels(input.closest('form'));
    return;
  }
  if (input.name === 'file_storage') {
    syncStoragePanels(input.closest('form'));
    return;
  }
  if (input.name === 'storage_hard_days') {
    const form = input.closest('form');
    const renew = form && form.querySelector('[name="file_renew_days"]');
    const hard = Math.max(1, Math.min(365, Math.floor(Number(input.value) || 60)));
    if (renew) {
      renew.max = String(hard);
      if (Number(renew.value) > hard) renew.value = String(hard);
    }
    const maxSave = form && form.querySelector('[name="max_save_seconds"]');
    if (maxSave) {
      const saveMax = Math.min(30, hard);
      maxSave.max = String(saveMax);
      if (Number(maxSave.value) > saveMax) maxSave.value = String(saveMax);
    }
    return;
  }
  // 次数式过期时把输入框上限切成管理员配置的 max_expire_count。
  if (input.name === 'expire_style') {
    const form = input.closest('form');
    const valueInput = form && form.querySelector('input[name="expire_value"]');
    if (valueInput) {
      const maxCount = Number(valueInput.dataset.countMax || 0);
      if (input.value === 'count') {
        if (maxCount) valueInput.max = String(maxCount);
        if (!valueInput.value || Number(valueInput.value) < 1) valueInput.value = '1';
      } else {
        valueInput.removeAttribute('max');
      }
    }
  }
  // 筛选表单里的下拉框即时生效，省一次点击。
  if (input.tagName === 'SELECT') {
    const form = input.closest('form[data-filter]');
    if (form) {
      applyFilterForm(form);
      renderRoute();
    }
  }
}

function applyFilterForm(form) {
  const key = form.dataset.filter;
  const list = state.lists[key];
  if (!list) return;
  const data = new FormData(form);
  for (const [name, value] of data.entries()) list[name] = String(value);
  list.page = 1;
}

async function onSubmit(event) {
  const form = event.target.closest('form[data-form]');
  if (!form) {
    const filterForm = event.target.closest('form[data-filter]');
    if (filterForm) {
      event.preventDefault();
      applyFilterForm(filterForm);
      renderRoute();
    }
    return;
  }
  event.preventDefault();
  const kind = form.dataset.form;
  const submit = form.querySelector('button[type="submit"]');
  const original = submit ? submit.innerHTML : '';
  if (submit) {
    submit.disabled = true;
    submit.innerHTML = '<span class="spinner"></span> 处理中...';
  }
  try {
    await handleForm(kind, form);
  } catch (error) {
    if (!error || error.status !== 401) handleActionError(error);
  } finally {
    if (submit) {
      submit.disabled = false;
      submit.innerHTML = original;
    }
  }
}

async function handleForm(kind, form) {
  const data = Object.fromEntries(new FormData(form).entries());
  if (kind === 'login') {
    const detail = await api('/auth/login', {
      method: 'POST',
      body: { account: data.account, password: data.password },
      auth: false,
    });
    acceptLogin(detail);
    return;
  }
  if (kind === 'register') {
    if (data.password !== data.confirm && data.confirm !== undefined) throw new Error('两次输入的密码不一致');
    const detail = await api('/auth/register', {
      method: 'POST',
      body: { username: data.username, email: data.email, password: data.password, code: data.code || '' },
      auth: false,
    });
    acceptLogin(detail);
    toast('注册成功', 'success');
    return;
  }
  if (kind === 'email-login') {
    const detail = await api('/auth/email-login', {
      method: 'POST',
      body: { email: data.email, code: data.code },
      auth: false,
    });
    acceptLogin(detail);
    return;
  }
  if (kind === 'forgot') {
    if (!data.password) throw new Error('请填写新密码');
    const detail = await api('/auth/reset-password', {
      method: 'POST',
      body: { email: data.email, code: data.code, new_password: data.password },
      auth: false,
    });
    state.me = { user: detail.user, is_admin: false };
    state.authChecked = true;
    toast('密码已重置', 'success');
    finishAuthNavigation(state.me);
    return;
  }
  if (kind === 'upload-file' || kind === 'upload-text') {
    if (!(await ensureUploadCaptcha())) return;
    if (kind === 'upload-file' && Number((state.shareConfig || {}).enable_chunk) === 1) {
      await uploadChunkedFile(form);
      return;
    }
    const payload = new FormData(form);
    const endpoint = kind === 'upload-file' ? '/share/file/' : '/share/text/';
    const result = await api(endpoint, { method: 'POST', body: payload });
    showShareResult(result.code, kind === 'upload-file' ? result.name : 'Text');
    return;
  }
  if (kind === 'setup-password') {
    if (data.new_password !== data.confirm) throw new Error('两次输入的新密码不一致');
    const wasChanging = !!(state.me && state.me.user && state.me.user.has_password);
    const result = await api('/auth/password', {
      method: 'POST',
      body: { current_password: data.current_password || '', new_password: data.new_password },
    });
    state.me = { user: result.user || (state.me && state.me.user), is_admin: !!(result.is_admin || (state.me && state.me.is_admin)) };
    state.authChecked = true;
    toast(wasChanging ? '密码已修改，现在可以使用控制台' : '密码已设置，现在可以使用用户名或邮箱登录', 'success');
    finishAuthNavigation(state.me);
    return;
  }
  if (kind === 'password') {
    if (data.new_password !== data.confirm) throw new Error('两次输入的新密码不一致');
    const result = await api('/auth/password', {
      method: 'POST',
      body: { current_password: data.current_password || '', new_password: data.new_password },
    });
    if (result.user) state.me = { ...(state.me || {}), user: result.user, is_admin: result.is_admin || (state.me && state.me.is_admin) };
    toast('密码已更新', 'success');
    form.reset();
    return;
  }
  if (kind === 'admin-password') {
    if (data.new_password !== data.confirm) throw new Error('两次输入的新密码不一致');
    const result = await api('/auth/password', {
      method: 'POST',
      body: { current_password: data.current_password, new_password: data.new_password },
    });
    toast('管理员密码已更新，其他会话已失效', 'success');
    form.reset();
    return;
  }
  if (kind === 'admin-username') {
    if (!data.username || !data.username.trim()) throw new Error('请填写管理员账号');
    const result = await api('/admin/username', {
      method: 'POST',
      body: { current_password: data.current_password, username: data.username.trim() },
    });
    if (result.user) {
      state.me = { ...(state.me || {}), user: result.user, is_admin: true };
    }
    toast('管理员账号已更新，请使用新账号登录', 'success');
    form.reset();
    renderRoute();
    return;
  }
  if (kind === 'user-save') {
    await saveUserModal(form);
    return;
  }
  if (kind === 'user-reset-form') {
    const id = form.dataset.id;
    if (data.password !== data.confirm) throw new Error('两次输入的密码不一致');
    await api(`/admin/users/${id}/reset-password`, {
      method: 'POST',
      body: { password: data.password, force_change: data.force_change === 'on' },
    });
    closeModal();
    toast('密码已重置', 'success');
    return;
  }
  if (kind === 'provider-save') {
    await saveProviderModal(form);
    return;
  }
  if (kind === 'auth-settings') {
    await saveAuthSettings(form);
    return;
  }
  if (kind === 'advanced-settings') {
    await saveAdvancedSettings(form);
    return;
  }
  if (kind === 'avatar') {
    const result = await api('/user/avatar', {
      method: 'PATCH',
      body: { avatar: String(data.avatar || '').trim() },
    });
    if (state.me && result && result.user) state.me.user = result.user;
    toast('头像已更新', 'success');
    renderRoute();
    return;
  }
  if (kind === 'file-rename') {
    const id = form.dataset.id;
    const name = String(data.name || '').trim();
    if (!name) throw new Error('请填写文件名称');
    await api(`/user/files/${id}`, { method: 'PATCH', body: { name } });
    closeModal();
    toast('名称已更新', 'success');
    renderRoute();
    return;
  }
  if (kind === 'file-renew') {
    const id = form.dataset.id;
    const days = Number(data.days || 7);
    if (!Number.isFinite(days) || days < 1) throw new Error('续期天数必须大于 0');
    const result = await api(`/user/files/${id}/renew`, {
      method: 'POST',
      body: { days: Math.floor(days), current_password: data.current_password || '' },
    });
    closeModal();
    toast(`续期成功，到期时间 ${fmtDateTime(result.expire_at)}`, 'success');
    renderRoute();
    return;
  }
  if (kind === 'blacklist-add') {
    const duration = String(data.duration_minutes || '').trim();
    const body = { ip: String(data.ip || '').trim(), reason: String(data.reason || '').trim() };
    if (duration) {
      const n = Number(duration);
      if (!Number.isFinite(n) || n < 1) throw new Error('封禁时长必须为正整数分钟');
      body.duration_minutes = Math.floor(n);
    }
    await api('/admin/ip-blacklist', { method: 'POST', body });
    closeModal();
    toast('已添加到黑名单', 'success');
    renderRoute();
    return;
  }
  throw new Error(`未知表单：${kind}`);
}

function acceptLogin(detail) {
  state.me = { user: detail.user, is_admin: !!detail.is_admin };
  state.authChecked = true;
  state.configError = null;
  state.loginNotice = '';
  state.loginNoticeInfo = false;
  if (detail.user && detail.user.must_change_password) {
    toast(
      detail.user.has_password
        ? '请先修改临时密码'
        : '请先设置登录密码',
      'success',
    );
    navigate('setup-password');
    return;
  }
  const externalNext = consumeExternalNext();
  if (externalNext) {
    window.location.href = externalNext;
    return;
  }
  toast('登录成功', 'success');
  navigate(consumeNextRoute(state.me));
}

/* ------------------------------ 弹窗 ------------------------------ */

let lastFocusedElement = null;

function openModal({ title, body, footer = '', wide = false }) {
  lastFocusedElement = document.activeElement;
  modalRoot.innerHTML = `
    <div class="modal-backdrop" data-modal-backdrop>
      <div class="modal ${wide ? 'wide' : ''}" role="dialog" aria-modal="true" aria-labelledby="modal-title" tabindex="-1">
        <div class="modal-head"><h3 id="modal-title">${e(title)}</h3><button class="icon-btn" type="button" data-close-modal aria-label="关闭弹窗" title="关闭">${icon('x')}</button></div>
        <div class="modal-body">${body}</div>
        <div class="modal-foot">${footer}</div>
      </div>
    </div>`;
  const dialog = modalRoot.querySelector('.modal');
  if (dialog) dialog.focus();
}

function closeModal() {
  modalRoot.innerHTML = '';
  if (lastFocusedElement && typeof lastFocusedElement.focus === 'function') {
    lastFocusedElement.focus();
  }
  lastFocusedElement = null;
}

function openUserModal(user) {
  const isEdit = !!user;
  const quota = user ? (user.quota_overrides || {}) : {};
  const bytesToMb = (value) => Number(value || 0) > 0 ? Math.round((Number(value) / 1048576) * 10) / 10 : 0;
  openModal({
    title: isEdit ? `编辑用户 · ${user.username}` : '新建用户',
    wide: true,
    body: `
      <form data-form="user-save" data-id="${isEdit ? user.id : ''}" class="form-grid">
        <div class="field"><label for="user-username">用户名</label><input class="input" id="user-username" name="username" value="${isEdit ? e(user.username) : ''}" required placeholder="2-32 位"><p class="field-hint">修改后请用新用户名登录，历史日志保留旧名称</p></div>
        <div class="field"><label for="user-email">邮箱</label><input class="input" id="user-email" name="email" type="email" value="${e(user ? user.email || '' : '')}" placeholder="可选"></div>
        ${isEdit ? '' : `<div class="field"><label for="user-password">初始密码</label><input class="input" id="user-password" name="password" type="password" autocomplete="new-password" required></div>`}
        ${isEdit ? '' : `<div class="field"><label for="user-role">角色</label><select class="select" id="user-role" name="role"><option value="user">普通用户</option><option value="admin">管理员</option></select></div>`}
        ${isEdit ? `
          <div class="field"><label for="user-status">状态</label><select class="select" id="user-status" name="status">
            <option value="active" ${user.status === 'active' ? 'selected' : ''}>正常</option>
            <option value="disabled" ${user.status === 'disabled' ? 'selected' : ''}>禁用</option>
          </select></div>
          <div class="field"><label for="user-role-edit">角色</label><select class="select" id="user-role-edit" name="role">
            <option value="user" ${user.role === 'user' ? 'selected' : ''}>普通用户</option>
            <option value="admin" ${user.role === 'admin' ? 'selected' : ''}>管理员</option>
          </select><p class="field-hint">账号永久有效；文件分享仍按各自有效期与取件次数自动失效</p></div>
        ` : ''}
        <div class="field"><label for="user-daily-upload-bytes">每日上传流量（MB）</label><input class="input" id="user-daily-upload-bytes" name="daily_upload_bytes" type="number" min="0" step="0.1" value="${quota.daily_upload_bytes == null ? '' : bytesToMb(quota.daily_upload_bytes)}" placeholder="跟随全局"><p class="field-hint">留空跟随全局；0 表示不限制</p></div>
        <div class="field"><label for="user-daily-download-bytes">每日下载流量（MB）</label><input class="input" id="user-daily-download-bytes" name="daily_download_bytes" type="number" min="0" step="0.1" value="${quota.daily_download_bytes == null ? '' : bytesToMb(quota.daily_download_bytes)}" placeholder="跟随全局"><p class="field-hint">留空跟随全局；0 表示不限制</p></div>
        <div class="field"><label for="user-daily-upload-count">每日上传次数</label><input class="input" id="user-daily-upload-count" name="daily_upload_count" type="number" min="0" value="${quota.daily_upload_count ?? ''}" placeholder="跟随全局"><p class="field-hint">留空跟随全局；0 表示不限制</p></div>
        <div class="field"><label for="user-daily-download-count">每日下载次数</label><input class="input" id="user-daily-download-count" name="daily_download_count" type="number" min="0" value="${quota.daily_download_count ?? ''}" placeholder="跟随全局"><p class="field-hint">留空跟随全局；0 表示不限制</p></div>
        <div class="field"><label for="user-download-bytes-limit">累计下载流量上限（MB）</label><input class="input" id="user-download-bytes-limit" name="download_bytes_limit" type="number" min="0" step="0.1" value="${quota.download_bytes_limit == null ? '' : bytesToMb(quota.download_bytes_limit)}" placeholder="跟随全局"><p class="field-hint">终身累计，达到后不能再下载；留空跟随全局，0 不限</p></div>
        <div class="field"><label for="user-storage-bytes-limit">存储空间上限（MB）</label><input class="input" id="user-storage-bytes-limit" name="storage_bytes_limit" type="number" min="0" step="0.1" value="${quota.storage_bytes_limit == null ? '' : bytesToMb(quota.storage_bytes_limit)}" placeholder="跟随全局"><p class="field-hint">按当前持有文件计算；留空跟随全局，0 不限</p></div>
        <div class="field full"><label for="user-remark">备注</label><input class="input" id="user-remark" name="remark" value="${e(user ? user.remark || '' : '')}" placeholder="用途、联系方式等"></div>
      </form>`,
    footer: `<button class="btn" type="button" data-close-modal>取消</button><button class="btn btn-primary" type="button" data-action="submit-user">保存</button>`,
  });
  // 表单在 body 内，footer 按钮通过事件代理提交
  const save = modalRoot.querySelector('[data-action="submit-user"]');
  if (save) {
    save.addEventListener('click', () => {
      const form = modalRoot.querySelector('form');
      if (form) form.requestSubmit();
    });
  }
}

async function saveUserModal(form) {
  const id = form.dataset.id;
  const raw = Object.fromEntries(new FormData(form).entries());
  const toBytes = (value) => {
    if (value === '' || value === undefined || value === null) return null;
    const num = Number(value);
    if (!Number.isFinite(num)) return null;
    return Math.round(Math.max(0, num) * 1048576);
  };
  const toCount = (value) => {
    if (value === '' || value === undefined) return null;
    const num = Number(value);
    return Number.isFinite(num) ? Math.max(0, Math.floor(num)) : null;
  };
  const body = {
    username: raw.username,
    email: raw.email || '',
    status: raw.status || undefined,
    role: raw.role || undefined,
    remark: raw.remark || '',
    daily_upload_bytes: toBytes(raw.daily_upload_bytes),
    daily_download_bytes: toBytes(raw.daily_download_bytes),
    daily_upload_count: toCount(raw.daily_upload_count),
    daily_download_count: toCount(raw.daily_download_count),
    download_bytes_limit: toBytes(raw.download_bytes_limit),
    storage_bytes_limit: toBytes(raw.storage_bytes_limit),
  };
  if (id) {
    await api(`/admin/users/${id}`, { method: 'PATCH', body });
  } else {
    body.password = raw.password;
    body.role = raw.role || 'user';
    await api('/admin/users', { method: 'POST', body });
  }
  closeModal();
  toast(id ? '用户已更新' : '用户已创建', 'success');
  renderRoute();
}

function openRenameFileModal(id, name) {
  openModal({
    title: '重命名分享',
    body: `<form data-form="file-rename" data-id="${e(id)}">
      <div class="field"><label for="file-rename-name">显示名称</label><input class="input" id="file-rename-name" name="name" value="${e(name)}" maxlength="255" required><p class="field-hint">仅修改显示名称，不影响口令、链接、大小与剩余取件次数</p></div>
    </form>`,
    footer: `<button class="btn" type="button" data-close-modal>取消</button><button class="btn btn-primary" type="submit" data-action="submit-file-rename">保存名称</button>`,
  });
  bindFooterSubmit('submit-file-rename');
}

function openFileRenewModal(id, name, defaultDays, maxExpireAt) {
  const authConfig = (state.config && state.config.auth) || {};
  const shareConfig = state.shareConfig || {};
  const hardDays = Number(authConfig.storage_hard_days || shareConfig.storage_hard_days || 365);
  openModal({
    title: `分享续期 · ${name}`,
    body: `<form data-form="file-renew" data-id="${e(id)}">
      <div class="field"><label for="file-renew-days">续期天数</label><input class="input" id="file-renew-days" name="days" type="number" min="1" max="${hardDays}" value="${Math.min(Number(defaultDays) || 7, hardDays)}" required><p class="field-hint">单次续期天数不能超过存储时间硬上限（${hardDays} 天）</p></div>
      <div class="field"><label for="file-renew-pw">当前登录密码</label><input class="input" id="file-renew-pw" name="current_password" type="password" autocomplete="current-password" required><p class="field-hint">需要重新验证密码，防止脚本仅凭 Cookie 自动续期</p></div>
      <div class="inline-note">续期只会延长到期时间，不会重置已用取件次数；续期成功后硬上限从续期时刻重新计算，新到期时间不会超过该硬上限。当前硬上限：${maxExpireAt ? e(fmtDateTime(maxExpireAt)) : '按存储策略计算'}。</div>
    </form>`,
    footer: `<button class="btn" type="button" data-close-modal>取消</button><button class="btn btn-primary" type="submit" data-action="submit-file-renew">确认续期</button>`,
  });
  bindFooterSubmit('submit-file-renew');
}

function adminAccessControlHtml(authData) {
  const values = (authData && authData.values) || {};
  return `
    <div class="stack settings-page">
      <form data-form="auth-settings" class="card settings-section">
        <div class="card-head"><div><h2>自动防护策略</h2><p>重复失败达到阈值后自动临时拉黑来源 IP；到期后自动放行</p></div><span class="tag">${Number(values.ip_blacklist_enabled ?? 1) === 1 ? '自动拉黑已开启' : '自动拉黑已关闭'}</span></div>
        <div class="card-body">
          ${switchRow('ip_blacklist_enabled', '启用自动拉黑', '关闭后只保留手动维护的黑名单规则', Number(values.ip_blacklist_enabled) === 1)}
          <div class="form-grid" style="margin-top:14px">
            ${numberField('失败次数阈值（次）', 'ip_blacklist_threshold', values.ip_blacklist_threshold ?? 10, '窗口内累计失败达到该次数即自动拉黑，3-100 次', 'min="3" max="100"')}
            ${numberField('统计窗口（分钟）', 'ip_blacklist_window_minutes', values.ip_blacklist_window_minutes ?? 10, '超过窗口后失败计数重新开始，1-1440 分钟', 'min="1" max="1440"')}
            ${numberField('自动封禁时长（分钟）', 'ip_blacklist_duration_minutes', values.ip_blacklist_duration_minutes ?? 60, '自动拉黑到期后自动放行，1-10080 分钟', 'min="1" max="10080"')}
          </div>
          <div class="inline-note" style="margin-top:14px">${icon('shield', 14)} 自动拉黑与手动添加的 IP 都会显示在「IP黑名单」页面；如需手动添加、查看或移除规则，请前往该页面。<button class="btn btn-sm" type="button" data-nav="admin/ip-blacklist" style="margin-left:8px">前往 IP黑名单</button></div>
        </div>
        ${settingsActions('保存自动防护策略')}
      </form>
    </div>`;
}

function adminIPBlacklistHtml(data) {
  const list = listState('admin/blacklist', {});
  return `
    <div class="stack settings-page">
      <div class="card">
        <div class="card-head"><div><h2>IP 黑名单</h2><p>可添加 IP 或 CIDR；自动拉黑与手动添加都会出现在列表中</p></div>
          <button class="btn btn-primary btn-sm" type="button" data-action="blacklist-add">${icon('plus')}添加黑名单</button></div>
        <div class="card-body" style="padding-bottom:0">
          <form class="toolbar" data-filter="admin/blacklist">
            <input class="input" name="keyword" value="${e(list.keyword || '')}" placeholder="搜索 IP / 原因 / 操作人" aria-label="搜索黑名单">
            <select class="select" name="source" aria-label="按来源筛选">
              <option value="" ${!list.source ? 'selected' : ''}>全部来源</option>
              <option value="auto" ${list.source === 'auto' ? 'selected' : ''}>自动拉黑</option>
              <option value="manual" ${list.source === 'manual' ? 'selected' : ''}>手动添加</option>
            </select>
            <button class="btn" type="submit">${icon('search')}筛选</button>
          </form>
        </div>
        <div class="table-wrap"><table>
          <thead><tr><th>IP / CIDR</th><th>状态</th><th>来源</th><th>失败次数</th><th>到期时间</th><th>原因</th><th>操作人</th><th>更新时间</th><th></th></tr></thead>
          <tbody>${(data.data || []).map((row) => `<tr>
            <td class="nowrap"><span class="tag tag-ip mono" data-tooltip-full="${e(row.ip)}">${e(row.ip)}</span></td>
            <td class="nowrap">${row.is_expired ? badge('已过期', 'warning') : badge('生效中', 'danger')}</td>
            <td class="nowrap">${row.source === 'manual' ? badge('手动', 'accent') : badge('自动', 'warning')}</td>
            <td class="nowrap">${Number(row.failure_count || 0)}</td>
            <td class="cell-sub nowrap">${row.expires_at ? fmtDateTime(row.expires_at) : '永久（手动）'}</td>
            <td>${ellipsisText(row.reason || '—', 'cell-sub', '240px')}</td>
            <td>${ellipsisText(row.created_by || '系统', 'cell-sub', '140px')}</td>
            <td class="cell-sub nowrap">${fmtDateTime(row.updated_at)}</td>
            <td class="actions-cell"><button class="btn btn-sm btn-danger" type="button" data-action="blacklist-delete" data-id="${row.id}" data-ip="${e(row.ip)}" aria-label="移除 ${e(row.ip)}">${icon('trash')}移除</button></td>
          </tr>`).join('') || `<tr><td colspan="9">${emptyBlock('黑名单为空', '连续失败达到阈值后会自动出现在这里', 'shield')}</td></tr>`}</tbody>
        </table></div>
        ${pager(data, 'admin/blacklist')}
      </div>
    </div>`;
}

function openBlacklistModal() {
  openModal({
    title: '添加到 IP 黑名单',
    body: `<form data-form="blacklist-add">
      <div class="field"><label for="blacklist-ip">IP 或 CIDR</label><input class="input" id="blacklist-ip" name="ip" placeholder="例如 203.0.113.5 或 2001:db8::/64" required></div>
      <div class="field"><label for="blacklist-reason">拉黑原因</label><input class="input" id="blacklist-reason" name="reason" placeholder="例如：恶意爆破取件码"></div>
      <div class="field"><label for="blacklist-duration">封禁时长（分钟，留空表示永久）</label><input class="input" id="blacklist-duration" name="duration_minutes" type="number" min="1" max="525600" placeholder="留空 = 永久有效"></div>
      <div class="inline-note">不能拉黑当前操作 IP 或本机回环地址；自动拉黑规则到期后自动失效。</div>
    </form>`,
    footer: `<button class="btn" type="button" data-close-modal>取消</button><button class="btn btn-primary" type="submit" data-action="submit-blacklist-add">确认添加</button>`,
  });
  bindFooterSubmit('submit-blacklist-add');
}

function openResetModal(id, name) {
  openModal({
    title: `重置密码 · ${name}`,
    body: `<form data-form="user-reset-form" data-id="${id}">
      <div class="field"><label for="reset-password">新密码</label><input class="input" id="reset-password" name="password" type="password" autocomplete="new-password" required></div>
      <div class="field"><label for="reset-confirm">确认密码</label><input class="input" id="reset-confirm" name="confirm" type="password" autocomplete="new-password" required></div>
      <div class="field"><label style="display:flex;align-items:center;gap:8px"><input type="checkbox" name="force_change" checked> 要求用户登录后修改密码</label></div>
    </form>`,
    footer: `<button class="btn" type="button" data-close-modal>取消</button><button class="btn btn-primary" type="submit" data-action="submit-reset">重置密码</button>`,
  });
  bindFooterSubmit('submit-reset');
}

function bindFooterSubmit(action) {
  const button = modalRoot.querySelector(`[data-action="${action}"]`);
  if (button) {
    button.addEventListener('click', () => {
      const form = modalRoot.querySelector('form');
      if (form) form.requestSubmit();
    });
  }
}

function openProviderModal(provider) {
  const isEdit = !!provider;
  const value = (key, fallback = '') => e(provider ? provider[key] ?? fallback : fallback);
  openModal({
    title: isEdit ? `编辑 OAuth 服务商 · ${provider.name}` : '新增 OAuth 服务商',
    wide: true,
    body: `<form data-form="provider-save" data-id="${isEdit ? provider.id : ''}">
      <div class="form-grid">
        <div class="field"><label for="provider-name">名称</label><input class="input" id="provider-name" name="name" value="${value('name')}" required placeholder="例如：清羽 SSO"></div>
        <div class="field"><label for="provider-slug">标识（slug）</label><input class="input" id="provider-slug" name="slug" value="${value('slug')}" required placeholder="qingyu-sso"></div>
        <div class="field"><label for="provider-client-id">Client ID</label><input class="input" id="provider-client-id" name="client_id" value="${value('client_id')}" required></div>
        <div class="field"><label for="provider-client-secret">Client Secret</label><input class="input" id="provider-client-secret" name="client_secret" type="password" value="" placeholder="${isEdit ? '留空表示不修改' : '必填'}" ${isEdit ? '' : 'required'} autocomplete="new-password"></div>
        <div class="field full"><label for="provider-auth-url">授权地址 Authorization URL</label><input class="input" id="provider-auth-url" name="auth_url" value="${value('auth_url')}" required placeholder="https://sso.example.com/oauth/authorize"></div>
        <div class="field full"><label for="provider-token-url">令牌地址 Token URL</label><input class="input" id="provider-token-url" name="token_url" value="${value('token_url')}" required placeholder="https://sso.example.com/oauth/token"></div>
        <div class="field full"><label for="provider-userinfo-url">用户信息地址 UserInfo URL</label><input class="input" id="provider-userinfo-url" name="userinfo_url" value="${value('userinfo_url')}" required placeholder="https://sso.example.com/oauth/userinfo"></div>
        <div class="field"><label for="provider-scopes">Scopes</label><input class="input" id="provider-scopes" name="scopes" value="${value('scopes', 'openid profile email')}"></div>
        <div class="field"><label for="provider-id-field">用户唯一标识字段</label><input class="input" id="provider-id-field" name="id_field" value="${value('id_field', 'sub')}" placeholder="sub"></div>
        <div class="field"><label for="provider-email-field">邮箱字段</label><input class="input" id="provider-email-field" name="email_field" value="${value('email_field', 'email')}" placeholder="email"></div>
        <div class="field"><label for="provider-name-field">昵称字段</label><input class="input" id="provider-name-field" name="name_field" value="${value('name_field', 'name')}" placeholder="name"></div>
      </div>
      <div class="switch-row"><div class="switch-copy"><strong>启用服务商</strong><span>启用后才会出现在登录页</span></div>
        <label class="switch"><input type="checkbox" name="enabled" aria-label="启用服务商" ${isEdit && provider.enabled ? 'checked' : ''}><i></i></label></div>
    </form>`,
    footer: `<button class="btn" type="button" data-close-modal>取消</button><button class="btn btn-primary" type="submit" data-action="submit-provider">保存</button>`,
  });
  bindFooterSubmit('submit-provider');
}

async function saveProviderModal(form) {
  const raw = Object.fromEntries(new FormData(form).entries());
  const id = form.dataset.id;
  const body = {
    slug: String(raw.slug || '').trim(),
    name: String(raw.name || '').trim(),
    enabled: raw.enabled === 'on',
    client_id: String(raw.client_id || '').trim(),
    client_secret: String(raw.client_secret || ''),
    auth_url: String(raw.auth_url || '').trim(),
    token_url: String(raw.token_url || '').trim(),
    userinfo_url: String(raw.userinfo_url || '').trim(),
    scopes: String(raw.scopes || 'openid profile email').trim(),
    id_field: String(raw.id_field || 'sub').trim(),
    email_field: String(raw.email_field || 'email').trim(),
    name_field: String(raw.name_field || 'name').trim(),
  };
  if (id) {
    await api(`/admin/oauth-providers/${id}`, { method: 'PATCH', body });
  } else {
    if (!body.client_secret) throw new Error('请填写 Client Secret');
    await api('/admin/oauth-providers', { method: 'POST', body });
  }
  closeModal();
  toast('OAuth 服务商已保存', 'success');
  renderRoute();
}

async function saveAdvancedSettings(form) {
  const formData = new FormData(form);
  const values = {};
  const keepSecret = new Set(['s3_secret_access_key', 'aws_session_token', 'webdav_password', 'onedrive_password']);
  for (const [name, raw] of formData.entries()) {
    const input = form.elements[name];
    if (input && input.type === 'checkbox') {
      values[name] = input.checked ? 1 : 0;
      continue;
    }
    if (input && input.type === 'number') {
      values[name] = Number(raw || 0);
      continue;
    }
    const value = String(raw);
    if (keepSecret.has(name) && !value) continue;
    values[name] = value;
  }
  form.querySelectorAll('input[type="checkbox"][name]').forEach((input) => {
    if (!(input.name in values)) values[input.name] = 0;
  });
  await api('/admin/config/update', { method: 'PATCH', body: values });
  state.shareConfig = null;
  try {
    state.config = await api('/auth/config', { auth: false });
    applySiteBranding();
  } catch (error) { /* 保存已成功，配置刷新失败时保留现有站点信息 */ }
  toast('高级设置已保存', 'success');
  if (form.querySelector('[name="custom_css"], [name="custom_js"]')) {
    // Reload so the newly versioned custom CSS/JS assets are picked up immediately.
    window.setTimeout(() => window.location.reload(), 200);
    return;
  }
  renderRoute();
}

async function saveAuthSettings(form) {
  const formData = new FormData(form);
  const values = {};
  for (const [name, raw] of formData.entries()) {
    if (name === 'expire_style') {
      (values[name] = values[name] || []).push(String(raw));
      continue;
    }
    const input = form.elements[name];
    let value = raw;
    if (input && input.dataset && input.dataset.unit === 'mb') {
      value = Math.round(Number(raw || 0) * 1048576);
    } else if (input && input.dataset && input.dataset.unit === 'days') {
      value = Math.round(Number(raw || 0) * 86400);
    } else if (input && input.type === 'number') {
      value = Number(raw || 0);
    }
    values[name] = value;
  }
  // 未选中的复选框不会进入 FormData，需要显式补 0；多选列表单独处理。
  form.querySelectorAll('input[type="checkbox"][name]').forEach((input) => {
    if (input.name === 'expire_style' || input.disabled) return;
    if (!(input.name in values)) values[input.name] = 0;
    else values[input.name] = input.checked ? 1 : 0;
  });
  // expire_style 只存在于上传策略表单；其他分页面只提交本页字段。
  if (form.querySelector('[name="expire_style"]') && !values.expire_style) values.expire_style = [];
  for (const secretKey of ['smtp_password', 'cap_secret', 'geetest_captcha_key', 'redis_url']) {
    if (!values[secretKey]) delete values[secretKey];
  }
  await api('/admin/auth-settings', { method: 'PATCH', body: { values } });
  state.shareConfig = null;
  try {
    state.config = await api('/auth/config', { auth: false });
    applySiteBranding();
  } catch (error) { /* 保存已成功，配置刷新失败时保留现有站点信息 */ }
  toast('设置已保存', 'success');
  renderRoute();
}

/* ------------------------------ 启动 ------------------------------ */

boot();
