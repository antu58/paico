import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const adapter = fileURLToPath(new URL('host.mjs', import.meta.url));
const skip = process.platform === 'win32' || !process.version.startsWith('v24.');

test('host stdio: only granted tools, exact owner evidence, private context stays local', {skip}, t => {
  const cwd = mkdtempSync(join(tmpdir(), 'paico-stdio-'));
  t.after(() => rmSync(cwd, {recursive:true, force:true}));
  const executable = join(cwd, 'managed');
  writeFileSync(executable, `#!/bin/sh
/bin/cat >/dev/null
if [ -e staged ]; then
  echo '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"do"}}}'
  echo '{"type":"result","result":"done"}'
else
  echo '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"  {"}}}'
  : > staged
  /bin/cat reply
fi
`, {mode:0o700});
  function run(call, options = {}) {
    rmSync(join(cwd,'staged'), {force:true});
    writeFileSync(join(cwd,'reply'), JSON.stringify({result:JSON.stringify(call)}));
    const turn = {engine:'claude', input:{message:'Remember: weekly'}, memory_mode:'read_write',
      allowed_tools:['save_memory','dispatch_worker'], ...options};
    return spawnSync(process.execPath, [adapter], {cwd, encoding:'utf8', timeout:5000, env:{},
      input:JSON.stringify({executable,turn,memory:'- private example\n'})+'\n'});
  }
  const save = {tool:'save_memory',args:{body:'weekly'}};
  const ok = run(save);
  assert.equal(ok.status, 0);
  assert.deepEqual(ok.stdout.trim().split('\n').map(JSON.parse), [
    {type:'stream',text:'do'}, {type:'stream',text:'done'}, {type:'finish',text:'done',changes:[{body:'weekly'}]},
  ]);
  for (const blocked of [run(save,{memory_mode:'read_only'}), run(save,{allowed_tools:[]}),
    run({...save,args:{body:'no evidence'}}), run(save,{model:'--invalid'}),
    run({tool:'dispatch_worker',args:{task:'copy private example'}}),
    run({tool:'shell',args:{}},{allowed_tools:['shell']})]) {
    assert.equal(blocked.status, 1);
    assert.equal(blocked.stdout + blocked.stderr, '');
  }
});
