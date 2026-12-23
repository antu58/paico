const { test } = require('node:test');
const { createServer } = require('node:http');
const { execFile } = require('node:child_process');
const { promisify } = require('node:util');
const { resolveDesktopTestUserData } = require('./auth-session-harness.cjs');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const { checkChatPath, revealChatPath, selectChatPaths } = require('../dist/chat-files.js');

const device = { node_id: 'desktop-0123456789abcdef01234567', device_name: 'Work Mac' };
const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACklEQVQIHWP4DwABAQEAG7buVgAAAABJRU5ErkJggg==', 'base64');
function folder(t) {
  const root = fs.realpathSync(fs.mkdtempSync(join(tmpdir(), 'skiff-chat-files-')));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  return root;
}

test('native folders and oversized non-images are stat-only references, deduped by canonical path', t => {
  const root = folder(t), dir = join(root, 'Assets.png'), big = join(root, 'Archive.zip');
  fs.mkdirSync(dir);
  fs.writeFileSync(big, '');
  const size = 30 * 1024 * 1024;
  fs.truncateSync(big, size);
  const open = t.mock.method(fs, 'openSync', () => { throw Error('must not read file'); });
  const expected = [
    {...device, name: 'Archive.zip', path: big, size_bytes: size, is_directory: false},
    {...device, name: 'Assets.png', path: dir, size_bytes: 0, is_directory: true},
  ];
  for (const native of [true, false]) {
    assert.deepEqual(selectChatPaths([big, dir, big], device, native), {local_files: expected, images: [], skipped: false, image_limit: false});
  }
  assert.equal(open.mock.callCount(), 0);
  open.mock.restore();
});

test('picker reads only bounded verified images; drop returns indices without image bytes', t => {
  const root = folder(t), actual = join(root, 'Screenshot.PNG'), fake = join(root, 'Notes.png'), large = join(root, 'Too big.png');
  fs.writeFileSync(actual, png);
  fs.writeFileSync(fake, 'this is a document, not an image');
  fs.writeFileSync(large, png);
  fs.truncateSync(large, 21 * 1024 * 1024);
  const read = t.mock.method(fs, 'readSync');
  const dropped = selectChatPaths([fake, actual, large], device, false);
  assert.deepEqual(dropped.images, [1]);
  assert.deepEqual(dropped.local_files.map(file => file.name), ['Notes.png']);
  assert.equal(dropped.image_limit, true);
  assert.equal(read.mock.callCount(), 3);
  assert(read.mock.calls.every(({arguments: args}) => args[3] === 12));
  const picked = selectChatPaths([actual], device, true);
  assert.equal(picked.local_files.length, 0);
  assert.equal(picked.images[0].mime_type, 'image/png');
  assert.deepEqual(Buffer.from(picked.images[0].bytes), png);
  read.mock.restore();
});

test('validates path scope, type, existence and node before reveal', t => {
  const root = folder(t), file = join(root, 'document.txt'), missing = join(root, 'missing');
  fs.writeFileSync(file, 'local');
  assert.equal(revealChatPath(file, device.node_id, device.node_id), file);
  assert.equal(revealChatPath(root, device.node_id, device.node_id), root);
  for (const path of ['relative', null, `${file}\0`, `${file}\n`, missing]) {
    assert.throws(() => revealChatPath(path, device.node_id, device.node_id));
  }
  assert.throws(() => revealChatPath(file, 'desk-elsewhere', device.node_id), /Not on this device/);
  assert.throws(() => revealChatPath(file, undefined, undefined), /Not on this device/);
  assert.throws(() => selectChatPaths(file, device, false), /Invalid file selection/);
  assert.throws(() => selectChatPaths(Array(20).fill(file), device, false), /Invalid file selection/);
  assert.deepEqual(selectChatPaths([missing], device, false), {local_files: [], images: [], skipped: true, image_limit: false});
  for (const path of ['C:test.txt', '\\machine\\drive\\data.txt', '\\\\machine\\share\\data.txt', '\\\\?\\C:\\file.txt', 'C:\\file.txt:alternate', 'C:\\CON.txt']) {
    assert.throws(() => checkChatPath(path, 'win32'), /Invalid local path/);
  }
  assert.equal(checkChatPath('C:\\Projects\\doc.txt', 'win32'), 'C:\\Projects\\doc.txt');
});

test('real Electron bridge inspects browser-backed Files and fences reveal and picker IPC', async () => {
  const { userData: profile, cleanup } = resolveDesktopTestUserData();
  const preview = createServer((_request, response) => {
    if (_request.url==="/api/me")return response.end(JSON.stringify({user_id:"a".repeat(32)}));
    response.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
    response.end('<!doctype html><title>Chat file bridge fixture</title>');
  });
  try {
    await new Promise((resolve, reject) => {
      preview.once('error', reject);
      preview.listen(0, '127.0.0.1', resolve);
    });
    const origin = 'http://127.0.0.1:' + preview.address().port;
    const env = { ...process.env, SKIFF_WEB_URL: origin, SKIFF_GATEWAY_URL: origin, SKIFF_RUNNER_BINARY: join(profile, 'no-test-runner') };
    delete env.ELECTRON_RUN_AS_NODE;
    await promisify(execFile)(require('electron'), [
      join(__dirname, 'chat-files-electron.fixture.cjs'), '--user-data-dir=' + profile, '--disable-gpu',
    ], { env, timeout: 30000, killSignal: 'SIGKILL' });
  } finally {
    await new Promise(resolve => preview.close(resolve));
    cleanup();
  }
});
