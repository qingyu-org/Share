"""静态锁定控制台分片上传接入：启用开关、进度/取消/续传与同源分片 API。"""

import shutil
import subprocess
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parent.parent


def _console_js() -> str:
    return (ROOT / "console" / "app.js").read_text(encoding="utf-8")


def test_chunk_upload_ui_is_gated_by_enable_chunk():
    js = _console_js()
    assert "Number(config.enable_chunk) === 1" in js
    assert "&& Number((state.shareConfig || {}).enable_chunk) === 1" in js
    assert "uploadChunkedFile(form)" in js


def test_chunk_upload_uses_existing_same_origin_shard_apis():
    js = _console_js()
    for path in (
        "/chunk/upload/init/",
        "/chunk/upload/complete/",
        "/chunk/upload/chunk/",
        "/chunk/upload/status/",
    ):
        assert path in js
    assert "method: 'DELETE'" in js


def test_chunk_upload_has_progress_cancel_and_resume():
    js = _console_js()
    assert "new AbortController()" in js
    assert "resume-chunk-upload" in js
    assert "cancel-chunk-upload" in js
    assert "status.completed && status.share_code" in js
    assert "task.uploaded.has(index)" in js
    assert "sha256File(file, task)" in js
    assert "await task.runPromise" in js
    assert "取消上传失败，请重试" in js


def test_hidden_progress_panel_is_respected_by_css():
    css = (ROOT / "console" / "app.css").read_text(encoding="utf-8")
    assert "[hidden] { display: none !important; }" in css
    assert ".upload-progress" in css


_NODE_HARNESS = r"""
const fs = require('fs');
const vm = require('vm');

let source = fs.readFileSync(process.argv[2], 'utf8');
source = source.replace(/boot\(\);\s*$/, '');
const noop = () => {};
const element = () => ({
  hidden: false,
  textContent: '',
  innerHTML: '',
  disabled: false,
  style: {},
  dataset: {},
  classList: { toggle: noop, add: noop, remove: noop },
  addEventListener: noop,
  querySelector: () => null,
  querySelectorAll: () => [],
  appendChild: noop,
  remove: noop,
});
const documentStub = {
  getElementById: element,
  createElement: element,
  querySelector: () => null,
  querySelectorAll: () => [],
  addEventListener: noop,
  body: element(),
};
const context = {
  console,
  setTimeout,
  clearTimeout,
  AbortController,
  FormData,
  Headers,
  URL,
  URLSearchParams,
  TextEncoder,
  document: documentStub,
  localStorage: { removeItem: noop, getItem: () => null, setItem: noop },
  location: { hash: '', pathname: '/' },
  navigator: {},
  history: {},
  addEventListener: noop,
  fetch: null,
};
vm.createContext(context);
vm.runInContext(source, context);

const events = { ui: [], toasts: [], shares: [], requests: [] };
context.updateChunkProgressUI = (task, status, options = {}) => {
  events.ui.push({ status, options, error: task.error });
};
context.clearChunkPanel = noop;
context.showShareResult = (code, name) => events.shares.push({ code, name });
context.toast = (message, type = '') => events.toasts.push({ message, type });

function response(status, payload) {
  return {
    ok: status >= 200 && status < 300,
    status,
    text: async () => JSON.stringify(payload),
  };
}

function makeTask(uploadId) {
  return {
    file: { name: 'a.bin', size: 4 },
    fileHash: 'hash',
    chunkSize: 4,
    uploadId: uploadId || null,
    totalChunks: 1,
    uploaded: new Set(),
    expireStyle: 'day',
    expireValue: 1,
    abortController: null,
    cancelled: false,
    running: false,
    error: '',
    discardPromise: null,
    runPromise: null,
  };
}

async function tick() {
  await Promise.resolve();
  await new Promise((resolve) => setImmediate(resolve));
}

(async () => {
  const state = vm.runInContext('state', context);
  const startChunkTask = vm.runInContext('startChunkTask', context);
  const cancelChunkUpload = vm.runInContext('cancelChunkUpload', context);

  // 1) Cancel while init is still pending: once init resolves, DELETE must be sent.
  let resolveInit;
  const pendingInit = new Promise((resolve) => { resolveInit = resolve; });
  context.fetch = async (path, init = {}) => {
    const method = (init && init.method) || 'GET';
    events.requests.push({ path, method });
    if (path === '/chunk/upload/init/') return pendingInit;
    if (path === '/chunk/upload/up-init' && method === 'DELETE') {
      return response(200, { detail: { message: 'ok' } });
    }
    throw new Error('unexpected request ' + path);
  };
  const initTask = makeTask(null);
  state.uploadTask = initTask;
  const runPromise = startChunkTask(initTask);
  await tick();
  if (events.requests.length !== 1 || events.requests[0].path !== '/chunk/upload/init/') {
    throw new Error('init was not started: ' + JSON.stringify(events.requests));
  }
  const cancelPromise = cancelChunkUpload();
  await tick();
  resolveInit(response(200, {
    detail: { upload_id: 'up-init', chunk_size: 4, total_chunks: 1, uploaded_chunks: [] },
  }));
  await Promise.all([runPromise, cancelPromise]);
  const deleteInit = events.requests.find(
    (r) => r.path === '/chunk/upload/up-init' && r.method === 'DELETE',
  );
  if (!deleteInit) {
    throw new Error('cancel during init did not send DELETE: ' + JSON.stringify(events.requests));
  }
  if (state.uploadTask !== null) throw new Error('task not cleared after cancel');

  // 2) Cancel cleanup failure keeps the task and allows retrying cancel.
  let deleteCalls = 0;
  context.fetch = async (path, init = {}) => {
    const method = (init && init.method) || 'GET';
    events.requests.push({ path, method });
    if (path === '/chunk/upload/up-fail' && method === 'DELETE') {
      deleteCalls += 1;
      if (deleteCalls === 1) return response(503, { detail: '临时文件清理失败' });
      return response(200, { detail: { message: 'ok' } });
    }
    throw new Error('unexpected request ' + path);
  };
  const failTask = makeTask('up-fail');
  state.uploadTask = failTask;
  events.toasts.length = 0;
  await cancelChunkUpload();
  if (state.uploadTask !== failTask) {
    throw new Error('failed cancel cleanup dropped the task');
  }
  if (!failTask.error || !failTask.error.includes('清理会话失败')) {
    throw new Error('failed cancel cleanup did not record error');
  }
  if (!events.toasts.some((t) => t.type === 'error')) {
    throw new Error('failed cancel cleanup did not toast an error');
  }
  await cancelChunkUpload();
  if (state.uploadTask !== null) {
    throw new Error('retry cancel did not clear the task');
  }
  if (!events.toasts.some((t) => t.message === '已取消上传')) {
    throw new Error('retry cancel did not report success');
  }

  // 3) Completed upload response lost: status recovers the existing share without re-upload.
  events.requests.length = 0;
  events.shares.length = 0;
  context.fetch = async (path, init = {}) => {
    const method = (init && init.method) || 'GET';
    events.requests.push({ path, method });
    if (path === '/chunk/upload/status/up-done') {
      return response(200, {
        detail: {
          upload_id: 'up-done',
          completed: true,
          share_code: 'CODE1',
          share_name: 'done.bin',
          total_chunks: 1,
          chunk_size: 4,
          uploaded_chunks: [],
        },
      });
    }
    throw new Error('unexpected request ' + path);
  };
  const doneTask = makeTask('up-done');
  state.uploadTask = doneTask;
  await startChunkTask(doneTask);
  if (events.shares.length !== 1 || events.shares[0].code !== 'CODE1') {
    throw new Error('completed status did not show existing share');
  }
  if (state.uploadTask !== null) throw new Error('completed task not cleared');

  process.stdout.write('OK');
})().catch((error) => {
  console.error(error && error.stack ? error.stack : error);
  process.exit(1);
});
"""


def test_console_cancel_and_resume_timing(tmp_path):
    node = shutil.which("node")
    if not node:
        pytest.skip("node is not available")
    script = tmp_path / "console_chunk_harness.js"
    script.write_text(_NODE_HARNESS, encoding="utf-8")
    proc = subprocess.run(
        [node, str(script), str(ROOT / "console" / "app.js")],
        cwd=ROOT,
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert proc.returncode == 0, proc.stderr + proc.stdout
    assert proc.stdout.strip() == "OK"
