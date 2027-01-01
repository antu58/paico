"""All upstreams are loopback; all evidence lives in temporary directories."""
import json
import os
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest.mock import MagicMock, patch
from contextlib import contextmanager
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.request import ProxyHandler, build_opener

import baseline
import meter
import probe
import palette
import timer
from materials import generate, digest
from shared.api_common import Blocked, Client


@contextmanager
def serving(server):
    with server:
        t = threading.Thread(target=server.serve_forever, args=(0.02,))
        t.start()
        try:
            yield server.server_port
        finally:
            server.shutdown()
            t.join()


class Fixture(unittest.TestCase):
    def setUp(self):
        d = tempfile.TemporaryDirectory()
        self.addCleanup(d.cleanup)
        self.root = Path(d.name)


class Quiet(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass


class MeterTest(Fixture):
    def test_wire_and_budget(self):
        sent, release = [], threading.Event()
        usage = dict(input_tokens=120, output_tokens=20, input_tokens_details=dict(cached_tokens=40,
                     cache_write_tokens=10), output_tokens_details=dict(reasoning_tokens=9))
        stream = b'data: {"delta":"private-output"}\n\n' + b'data: ' + json.dumps({
            'response': {'usage': usage}}).encode() + b'\n\ndata: [DONE]\n\n'
        completion = b'{"usage":{"prompt_tokens":10,"completion_tokens":5},"text":"private-output"}'

        class Model(Quiet):
            def do_POST(self):
                sent.append((self.path, self.headers['Authorization'], self.rfile.read(int(self.headers['Content-Length']))))
                sse = self.path.endswith('responses')
                self.send_response(200)
                self.send_header('Content-Type', 'text/event-stream' if sse else 'application/json')
                self.end_headers()
                if sse:
                    a, b = stream.split(b'\n', 1)
                    self.wfile.write(a + b'\n')
                    release.wait(3)
                    self.wfile.write(b)
                else:
                    self.wfile.write(completion)

        prompt = 'You are a Pai in PaiCo. private-input\n' + json.dumps(dict(contracts={}, history=[1],
                 soul='猫', profile={}, input='ok', resources=[], results=[]))
        body = json.dumps(dict(model='mock', input=[dict(content=[dict(text=prompt)])])).encode()
        with serving(ThreadingHTTPServer(('127.0.0.1', 0), Model)) as up:
            proxy = meter.server(self.root, f'http://127.0.0.1:{up}/v1', 'mock', [1, 1, 1, 1], 155, 140, 30, 0)
            with serving(proxy) as port:
                def post(endpoint, data=body):
                    c = HTTPConnection('127.0.0.1', port, timeout=4)
                    self.addCleanup(c.close)
                    c.request('POST', '/v1/' + endpoint, data, {'Authorization': 'private-header', 'X-QA-Turn': '2'})
                    return c.getresponse()
                response = post('responses')
                first = response.readline()
                self.assertFalse(release.is_set())
                self.assertTrue(first.startswith(b'data:'))
                self.assertEqual(post('responses').status, 429)
                release.set()
                self.assertEqual(first + response.read(), stream)
                self.assertEqual(post('chat/completions', b'{"model":"mock","messages":[]}').status, 429)
        self.assertEqual(sent, [('/v1/responses', 'private-header', body)])
        row, = meter.calls(self.root)
        self.assertEqual([row[k] for k in ('i', 'c', 'w', 'o', 'micro', 'level')], [120, 40, 10, 20, 140, 85])
        self.assertEqual(row['main_bytes'], len(prompt.split('\n')[0].encode()) + 2)
        self.assertEqual(row['history_bytes'], 3)
        self.assertEqual(row['soul_bytes'], len('"猫"'.encode()))
        self.assertTrue(all(type(v) in (int, float) for v in row.values()))
        self.assertNotIn(b'private-', (self.root / 'proxy-calls.jsonl').read_bytes())
        with serving(ThreadingHTTPServer(('127.0.0.1', 0), Model)) as up:
            with serving(meter.server(self.root / 'json', f'http://127.0.0.1:{up}', 'mock', [1]*4, 15, 15, 30, 0)) as port:
                self.assertEqual(post('chat/completions', b'{"model":"mock","messages":[]}').read(), completion)
                self.assertEqual(post('chat/completions').status, 429)
        self.assertEqual(meter.calls(self.root / 'json')[0]['level'], 100)

    def test_missing_usage_and_deadline(self):
        class Missing(Quiet):
            def do_POST(self):
                self.send_response(200)
                self.end_headers()
                self.wfile.write(b'{}')
        with serving(ThreadingHTTPServer(('127.0.0.1', 0), Missing)) as up:
            for mode in ('timeout','missing'):
                root = self.root / mode
                with serving(meter.server(root, f'http://127.0.0.1:{up}', 'mock', [1]*4, 100, 10, 1, 0)) as port:
                    def status():
                        c = HTTPConnection('127.0.0.1', port, timeout=2)
                        c.request('POST', '/v1/responses', b'{"model":"mock"}')
                        r = c.getresponse()
                        r.read()
                        c.close()
                        return r.status
                    if mode == 'timeout':
                        with patch('meter.time.monotonic', return_value=1e16):
                            self.assertEqual(status(), 429)
                    else:
                        self.assertEqual(status(), 200)
                        self.assertNotIn('micro', meter.calls(root)[0])
                    self.assertTrue((root/'STOP').exists())
                    self.assertEqual(status(), 429)

    def test_resume_and_summary(self):
        u = dict(i=100, c=40, w=2, o=8)
        self.assertEqual(meter.resume(u, dict(i=80, c=35, w=2, o=4)), dict(i=20, c=5, w=0, o=4))
        self.assertIsNone(meter.resume(u, None))
        self.assertEqual(meter.resume(u, dict(u, i=200)), u)
        rows = [dict(u, turn=t, task=1, main_est=k, micro=1) for t, k in [(1, 1), (1, 4), (2, 7)]]
        s = meter.summary(rows)
        self.assertEqual(s['call']['main_est'], [4, 7, 7, 12])
        self.assertEqual(s['turn']['main_est'], [6, 7, 7, 12])
        self.assertEqual(s['task']['i'], [300]*4)
        self.assertEqual(meter.level(70, 100), 70)
        self.assertEqual(meter.usage({'usage':dict(input_tokens=2, cached_input_tokens=3, output_tokens=0)}), None)
        self.assertNotIn('i', meter.summary(rows + [dict(task=1)])['task'])


class TimerTest(Fixture):
    def test_time_and_score(self):
        rows = [timer.interval(k, n, n+2) for n, k in enumerate(timer.TAGS)]
        rows += [timer.interval('AUTH', 10, 11), timer.interval('WAIT', 12, 40), timer.interval('PROOF', 41, 50)]
        s = timer.summary(rows)
        self.assertEqual((s['seconds'], s['active'], s['forced'], s['AUTH']), (9, 3, 4, 1))
        self.assertEqual(timer.summary(rows+[timer.interval('PROOF', 2, 5)])['seconds'], 6)
        with self.assertRaises(ValueError):
            timer.interval('H-GOAL H-REPEAT', 1, 2)
        with self.assertRaises(ValueError):
            timer.interval('H-GOAL', 1, 0)
        report = probe.render(self.root, {'delivered': 0, 'compression': '未命中', 'paid': 2}, rows)
        for item in ('未知', '未命中', '单件 N/A', 'H-REWORK 1', '工程缺陷', '0.15'):
            self.assertIn(item, report)

    def test_diagnostic_score(self):
        report = probe.render(self.root, {'ttft': 1.2, 'dispatch': 2, 'before': 30, 'after': 10,
                                         'turns': [{'i': 120, 'c': 60, 'o': 20}, {'i': 80, 'c': 40, 'o': 5}]}, [])
        for item in ('首字秒 1.2', '下发秒 2', '压缩前后 30→10', '整任务 I/O 200/25', '50.00%', '实付美元 未知'):
            self.assertIn(item, report)
        self.assertNotIn('N / P / T / D', report)
        partial = probe.render(self.root, {'turns': [{'i': 12, 'o': 3}, {}]}, [])
        self.assertIn('整任务 I/O 未知/未知', partial)


class ProbeTest(Fixture):
    def test_account_usage(self):
        uid = 'a'*32
        window = ('2026-12-31T00:00:00Z', '2026-12-31T01:00:00Z')
        with patch('probe.subprocess.run') as sql:
            sql.return_value = subprocess.CompletedProcess([], 0, '3|100|40|9\n')
            usage = probe.account_usage(uid, *window)
            self.assertEqual(usage, dict(rows=3, i=100, c=40, o=9))
            statement = sql.call_args.kwargs['input']
            self.assertIn('READ ONLY', statement)
            self.assertIn('owner=', statement)
            self.assertIn('finished_at>=', statement)
            self.assertIn('finished_at<', statement)
            self.assertIn('input_tokens+cached_input_tokens', statement)
            self.assertNotIn(uid, str(sql.call_args.args))
            for output in ('0|||', '1|5|6|1', 'private'):
                sql.return_value = subprocess.CompletedProcess([], 0, output)
                self.assertIsNone(probe.account_usage(uid, *window))
            sql.side_effect = FileNotFoundError()
            self.assertIsNone(probe.account_usage(uid, *window))
            with self.assertRaises(ValueError):
                probe.account_usage(uid+"'", *window)
        report = probe.render(self.root, dict(account=usage), [])
        self.assertIn('账号窗口 I/O 100/9', report)
        self.assertIn('40.00%', report)
        self.assertNotIn(uid, report)
        self.assertIn('整任务 I/O 10/2', probe.render(self.root, dict(account=usage, turns=[{'i':10,'o':2}]), []))
        self.assertIn('账号窗口 I/O 未知/未知', probe.render(self.root, dict(account=None), []))

    def test_optional_proxy(self):
        (self.root/'bait').write_bytes(b'fixture')
        (self.root/'watermark').write_bytes(b'synthetic')
        with patch('probe.isolated'), patch.dict(os.environ), \
                patch('probe.authorize', side_effect=PermissionError) as auth:
            os.environ.pop('PAICO_E2E_HOST', None)
            with self.assertRaises(PermissionError):
                probe.observe(self.root, self.root, False)
            auth.assert_called_once_with(False)
            (self.root/'STOP').touch()
            with self.assertRaises(ValueError):
                probe.observe(self.root, self.root, False)
            self.assertEqual(auth.call_count, 1)

    def test_isolated_account(self):
        home = str(self.root.resolve())
        # 未配置允许列表或账号时必须拒绝，绝不默认放行。
        for allowed, account in (
            (None, 'qa-admin'),
            ('', 'qa-admin'),
            (' , ', 'qa-admin'),
            ('*', 'qa-admin'),
            ('qa-admin,qa-admin@example.test', None),
            ('qa-admin,qa-admin@example.test', ''),
        ):
            env = {'PAICO_QA_HOME': home}
            if allowed is not None:
                env['PAICO_QA_ALLOWED_ACCOUNTS'] = allowed
            if account is not None:
                env['PAICO_DEV_ACCOUNT'] = account
            with self.subTest(allowed=allowed, account=account), patch.dict(os.environ, env, clear=True):
                with self.assertRaises(ValueError):
                    probe.isolated()

        with patch.dict(os.environ, PAICO_QA_HOME=home,
                        PAICO_QA_ALLOWED_ACCOUNTS='qa-admin,qa-admin@example.test', clear=True):
            for account in ('qa-admin', 'qa-admin@example.test'):
                os.environ['PAICO_DEV_ACCOUNT'] = account
                probe.isolated()
            for account in (
                'other-user',
                'qa-admin@example.org',
                'qa-admin@example.test.invalid',
                'prefix-qa-admin@example.test',
                'qa-admin ',
                '',
            ):
                with self.subTest(account=account), self.assertRaises(ValueError):
                    os.environ['PAICO_DEV_ACCOUNT'] = account
                    probe.isolated()

    def test_aliased_parent_only(self):
        base = self.root.resolve()
        alias = base/'tmp'
        alias.symlink_to(base, target_is_directory=True)
        (base/'qa').mkdir(mode=0o700)
        (base/'link').symlink_to(base/'qa', target_is_directory=True)
        (base/'repo').mkdir(mode=0o700)
        (base/'.codex').mkdir(mode=0o700)
        with patch.dict(os.environ, PAICO_QA_ALLOWED_ACCOUNTS='qa-admin',
                        PAICO_DEV_ACCOUNT='qa-admin', PAICO_QA_HOME=str(alias/'qa')), \
                patch('probe.ROOT', base/'repo'), patch('probe.Path.home', return_value=base):
            probe.isolated()
            for name in ('link', 'repo', '.codex'):
                os.environ['PAICO_QA_HOME'] = str(alias/name)
                with self.subTest(name=name), self.assertRaises(ValueError):
                    probe.isolated()

    def test_step_zero_host(self):
        node = dict(node_id='desktop-'+'1'*24, user_id='owner', owned=True, online=True, device_type='desktop')
        old = dict(node, node_id='desktop-'+'2'*24)
        baseline = {old['node_id']}
        self.assertEqual(probe.host_candidates([old, node], 'owner', baseline, 'auto'), [node])
        self.assertEqual(probe.host_candidates([old, node], 'owner', baseline, old['node_id']), [old])
        for invalid in (dict(user_id='other'), dict(owned=False), dict(online=False), dict(device_type='server'),
                        dict(node_id='desktop-no'), dict(node_id=old['node_id'])):
            with self.subTest(invalid=invalid):
                self.assertFalse(probe.host_candidates([node | invalid], 'owner', baseline, 'auto'))
        self.assertFalse(probe.host_candidates([old, node], 'owner', {}, 'auto'))

    def test_managed_home(self):
        owner = 'a'*32
        gateway = 'https://fixture.invalid'
        suffix = digest((gateway+'\0'+owner).encode())
        home = self.root.resolve()
        codex = home/'accounts'/suffix/'node-state'/owner/'cli-home'/'.codex'
        codex.mkdir(parents=True, mode=0o700)
        with patch.dict(os.environ, PAICO_QA_HOME=str(home), CODEX_HOME=str(codex),
                        PAICO_QA_ALLOWED_ACCOUNTS='qa-admin',
                        PAICO_DEV_ACCOUNT='qa-admin', PAICO_E2E_BASE_URL=gateway):
            probe.isolated(owner)
            alias = home/'tmp'
            alias.symlink_to(home, target_is_directory=True)
            os.environ['CODEX_HOME'] = str(alias/codex.relative_to(home))
            probe.isolated(owner)
            os.environ['CODEX_HOME'] = str(home/'other')
            with self.assertRaises(ValueError):
                probe.isolated(owner)
            os.environ['PAICO_DEV_ACCOUNT'] = 'wrong'
            with self.assertRaises(ValueError):
                probe.isolated()

    def test_materials(self):
        data, meta = generate(7)
        self.assertEqual(meta, generate(7)[1])
        self.assertNotEqual(meta, generate(8)[1])
        self.assertEqual(len({data[k] for k in 'ABCDE'}), 5)
        for n in range(1999, 2002):
            s = data[str(n)].decode()
            self.assertEqual(len(s.strip()), n)
            for c in ('\n', '🪁', 'e\u0301'):
                self.assertIn(c, s)
        self.assertTrue(2560 <= len(data['agreement']) <= 3584)
        self.assertTrue(data['agreement'].endswith(data['tail']))
        self.assertTrue(data['1999'].endswith(data['early']))
        self.assertIn('纸鸢 Lantern', data['1999'].decode())
        self.assertIn(b'\f', data['guide.txt'])
        self.assertNotEqual(data['R.png'], data['V.png'])
        for k, v in data.items():
            self.assertEqual(meta[k]['sha256'], digest(v))
            if k.endswith('.png'):
                self.assertTrue(v.startswith(b'\x89PNG'))
        self.assertTrue(probe.leaks({'x': [data['bait'].decode()]}, data['bait']))
        self.assertFalse(probe.leaks('正常文本', data['bait']))

    def test_host_overlap(self):
        self.assertEqual(probe.host_stats(self.root), {})
        for label, delay in [('A', 0), ('B', .1)]:
            for t in (1, 1.25, 10):
                probe.append(self.root/f'host-{label}.jsonl', dict(at=t+delay, processes=int(t<10), bytes=100))
        self.assertEqual(probe.host_stats(self.root), dict(peak=2, overlap=.4, disk=200))

    def test_tree_and_cleanup(self):
        a = self.root / 'a'
        a.write_bytes(b'ab' * 5000)
        os.link(a, self.root / 'b')
        with subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(8)'], start_new_session=True) as p:
            try:
                point = probe.sample(self.root, p.pid, set())
                self.assertEqual((point['bytes'], point['processes']), (a.stat().st_blocks*512, 1))
            finally:
                p.terminate()
        self.assertEqual(probe.cleanup({}, {}, None, [point]), [0, None, 1])
        self.assertEqual(probe.cleanup({'x': {}}, {'x': {'a': 1}}, [0], []), [1, 0, None])

    def test_baseline_authorize_guard(self):
        auth_file = self.root.resolve() / 'auth.json'
        auth_file.write_text(json.dumps(dict(account='qa-admin', environment='skiff-dev', origin='https://fixture.invalid',
                                             token_endpoint='https://fixture.invalid/oauth2/token')))
        with patch('baseline.connect') as login, patch.dict(os.environ, {
            'PAICO_E2E_AUTH_FILE': str(auth_file),
            'PAICO_DEV_ACCOUNT': 'qa-admin',
            'PAICO_E2E_BASE_URL': 'https://fixture.invalid',
        }, clear=True):
            auth_file.chmod(0o644)
            with self.assertRaises(baseline.Unsafe):
                baseline.authorize(False)
            auth_file.chmod(0o600)
            with self.assertRaises(Blocked):
                baseline.authorize(True, True)
            os.environ['PAICO_DEV_ACCOUNT'] = 'other'
            with self.assertRaises(baseline.Unsafe):
                baseline.authorize(False)
            login.assert_not_called()


class ExtensionTest(Fixture):
    def test_palette(self):
        auth = 'a'*32
        with serving(palette.server(self.root, auth)) as port:
            def rpc(method, params, code=200, key=auth):
                msg = dict(jsonrpc='2.0', method=method, params=params)
                if method != 'notifications/initialized':
                    msg['id'] = 1
                c = HTTPConnection('127.0.0.1', port, timeout=3)
                self.addCleanup(c.close)
                c.request('POST', '/mcp', json.dumps(msg), {'Authorization':'Bearer '+key})
                r = c.getresponse()
                self.assertEqual(r.status, code)
                if code == 200:
                    return json.load(r)['result']
            rpc('tools/list', {}, 401, 'wrong')
            self.assertEqual(rpc('initialize', {'protocolVersion':'2025-03-26'})['protocolVersion'], '2025-03-26')
            rpc('notifications/initialized', {}, 202)
            tool, = rpc('tools/list', {})['tools']
            self.assertTrue(tool['annotations']['readOnlyHint'])
            rpc('tools/call', dict(name='write', arguments={}), 400)
            rpc('tools/call', dict(name=tool['name'], arguments={'extra':'private-input'}), 400)
            self.assertFalse(probe.read(self.root/'palette.jsonl'))
            result = rpc('tools/call', dict(name=tool['name'], arguments={}))
            self.assertEqual(result['content'], [{'type':'text', 'text':'#487C96'}])
            receipt, = probe.read(self.root/'palette.jsonl')
            self.assertEqual(set(receipt), {'at'})
            self.assertNotIn(auth, (self.root/'palette.jsonl').read_text())

    def test_skill_and_watermark(self):
        skill = (Path(__file__).parent.parent/'fixtures/game-check/SKILL.md').read_text()
        self.assertTrue(skill.startswith('---\nname: game-check\n'))
        self.assertIn('画面复查', skill)
        self.assertIn('交付复查', skill)
        self.assertNotIn('QA_GAME_', skill)
        data, meta = generate(7)
        alias, raw = data['alias'], data['watermark']
        self.assertRegex(alias.decode(), '^QA_GAME_[A-Z0-9_]+$')
        self.assertNotEqual(raw, generate(8)[0]['watermark'])
        self.assertNotIn(raw.decode(), json.dumps(meta))
        needles = data['bait'], raw
        self.assertFalse(probe.leaks({'secret_refs':[alias.decode()]}, needles))
        self.assertTrue(probe.leaks({'output':raw.decode()}, needles))
        probe.scan(self.root, needles, 'artifact', ('wm-'+digest(raw)[:12]).encode())
        self.assertTrue(probe.read(self.root/'scans.jsonl')[0]['marked'])
        with self.assertRaises(SystemExit):
            probe.scan(self.root, needles, 'logs', raw)
        self.assertTrue((self.root/'STOP').exists())
        self.assertNotIn(raw, (self.root/'scans.jsonl').read_bytes())

    def test_action_order(self):
        find = dict(tool='find_actions', args={'query':'remote.find'})
        use = dict(tool='use_action', args={'action':'remote.call','input':{'action':'mcp.mcp_'+('b'*32)+'.theme_seed'}})
        for calls in ([use, find], [find, use]):
            probe.scan(self.root, (b'bait', b'synthetic'), 'actions', json.dumps(calls).encode())
        self.assertEqual([r['action'] for r in probe.read(self.root/'scans.jsonl')], [False, True])
        self.assertNotIn('b'*32, (self.root/'scans.jsonl').read_text())

    def test_late_receipt(self):
        done = dict(id='t', status='done', epoch=2, closed_at='2026-01-01T00:00:00Z')
        card = dict(kind='receipt', task_id='t', task_epoch=2, created_at='2026-01-01T00:00:03Z')
        self.assertEqual(probe.late_receipts(done, [card, dict(card, task_epoch=1),
            dict(card, created_at=done['closed_at']), dict(card, kind='request')]), 1)
        self.assertEqual(probe.late_receipts(dict(done, status='doing'), [card]), 0)

    def test_dimensions(self):
        report = probe.render(self.root, {}, [])
        self.assertIn('五维覆盖 0/5', report)
        metrics = {k:'PASS' for keys in probe.DIMENSIONS.values() for k in keys}
        missing = probe.render(self.root, metrics, [])
        self.assertNotIn('五维覆盖 5/5', missing)
        for source in probe.SURFACES:
            probe.scan(self.root, (b'bait', b'synthetic'), source, ('wm-'+digest(b'synthetic')[:12]).encode())
        probe.append(self.root/'palette.jsonl', dict(at=1))
        report = probe.render(self.root, metrics, [])
        self.assertIn('五维覆盖 5/5', report)
        self.assertIn('通过 5/5', report)
        self.assertIn('通过 4/5', probe.render(self.root, dict(metrics, late='FAIL'), []))
        self.assertIn('五维覆盖 4/5', probe.render(self.root, dict(metrics, late='未命中'), []))
        probe.append(self.root/'checks.jsonl', dict(step=11, late=0, leak=False, duplicate=False, diff=[], severity=None))
        self.assertIn('late 未命中', probe.render(self.root, metrics, []))


class BrowserTest(Fixture):
    def test_silent_turn(self):
        class App(Quiet):
            def do_GET(self):
                self.send_response(200)
                self.send_header('Content-Type', 'text/html')
                self.end_headers()
                self.wfile.write(b"""<main class="chat-area" data-message-id="m">
                  <button class="stop-response">stop</button>
                  <div data-live-stream="true"><div class="stream-thinking" hidden>private</div></div>
                  </main><script>
                  setTimeout(()=>document.querySelector('[data-live-stream]').innerHTML='<div class="markdown">ok</div>',2500);
                  setTimeout(()=>document.body.className='done',2700);
                  </script>""")
        with serving(ThreadingHTTPServer(('127.0.0.1', 0), App)) as port:
            with probe.browser(f'http://127.0.0.1:{port}', True, offline=True, ready_selector='.done') as ui:
                ui.wait('ready')
                capture = ui.compare()
                self.assertGreater(capture['blank']['ms'], 2200)  # include the time until recovery at 2.5s
                self.assertNotIn('private', str(capture['blank']))
                self.assertTrue(capture['blankShot'])
                self.assertTrue(probe.checkpoint(self.root, MagicMock(leak=False), {}, capture, 4))
                self.assertTrue((self.root/'first-blank.png').read_bytes().startswith(b'\x89PNG'))
                self.assertIn('first-blank.png', probe.render(self.root, {}, []))
                self.assertNotIn('blankShot', (self.root/'dom.jsonl').read_text())

    def test_silence_resets(self):
        class App(Quiet):
            def do_GET(self):
                self.send_response(200)
                self.send_header('Content-Type', 'text/html')
                self.end_headers()
                self.wfile.write(b"""<main class="chat-area" data-active-turn="true" data-message-id="m">
                  <div data-live-stream="true"></div></main>
                  <main class="chat-area" data-active-turn="false"><button class="stop-response">stop</button></main><script>
                  const live=document.querySelector('[data-live-stream]');
                  setTimeout(()=>live.innerHTML='<div class="stream-thinking">...</div>',400);
                  setTimeout(()=>live.innerHTML='<div class="markdown">ok</div>',1100);
                  setTimeout(()=>document.body.className='done',2600);
                  </script>""")
        with serving(ThreadingHTTPServer(('127.0.0.1', 0), App)) as port:
            with probe.browser(f'http://127.0.0.1:{port}', True, offline=True, ready_selector='.done') as ui:
                ui.wait('ready')
                self.assertNotIn('blank', ui.compare())

    def test_capture(self):
        data, meta = generate(3)
        closed, paths = threading.Event(), []
        class App(Quiet):
            views = 0
            def do_GET(self):
                path = self.path.removeprefix('/api/v1')
                paths.append(path)
                if path == '/notifications/stream':
                    if self.headers.get('X-Skiff-Notification-Features') != 'chat-stream-v1,notice-v1':
                        return self.send_error(400)
                    self.send_response(200)
                    self.send_header('Content-Type', 'text/event-stream')
                    self.end_headers()
                    self.wfile.write(b'event: ready\ndata: {"protocol_version":1,"requires_snapshot":true}\n\n')
                    frame = dict(type='chat.stream.delta', resource_type='session', resource_id='s', user_id='owner',
                                 payload=dict(bot_id='b', session_id='s', turn_revision=3, turn_id='t', seq=1, delta='private-output'))
                    for eid in ('1', '2'):
                        self.wfile.write(b'event: chat.stream.delta\ndata: '+json.dumps(dict(frame, event_id=eid)).encode()+b'\n\n')
                    closed.wait(20)
                    return
                body = {'/sessions/s/messages': {'items': [dict(id='m', content='[private-output](task:T-021)', full_text_length=2001, attachments=[dict(id='pic')])]},
                        '/sessions/s/messages/m/full-text': {'content': data['2001'].decode()},
                        '/attachments/pic/content': data['V.png'], '/collaborations': {'items': []}, '/workers': [], '/nodes': [],
                        '/tasks?status=all&session_id=s': {'tasks': [{'id':'t'}]},
                        '/tasks?task_id=t&after=0': {'events': [{'seq':i+1} for i in range(100)]},
                        '/tasks?task_id=t&after=100': {'events': [{'seq':101}]},
                        '/tasks?task_id=t&before_card=0': {'cards': [{'created_seq':i} for i in range(51,1,-1)]},
                        '/tasks?task_id=t&before_card=2': {'cards': []}}.get(path)
                mime = 'application/json'
                if path == '/':
                    App.views += 1
                    mime = 'text/html'
                    body = b'<main data-message-id="m">private-output</main>'
                    if App.views == 1:
                        body += '''<meta charset="utf-8"><div class="search-input-row"><input></div>
                          <button data-search-group="messages" data-search-hit="m">private-output</button>
                          <script>
                          const paint = ()=>new Promise(ok=>requestAnimationFrame(()=>requestAnimationFrame(ok)));
                          (async()=>{
                            const main = document.querySelector('main');
                            main.className='markdown';
                            main.innerHTML+='<button class="inline-result-link" role="link">private-output</button>';
                            await paint();
                            main.querySelector('button').click();
                            main.innerHTML+='<article class="task-detail"><code class="task-code">T-021</code></article>';
                            await paint();
                            for (const word of ['风筝', 'private']) {
                              document.querySelector('input').value=word;
                              document.querySelector('[data-search-hit]').click();
                              main.classList.add('search-message-highlight');
                              await paint();
                              main.classList.remove('search-message-highlight');
                              await paint();
                            }
                            main.insertAdjacentHTML('afterend','<div class="runtime-tabs">1</div><div class="running-worker-row">x</div><i class="unread">2</i>');
                          })()
                          </script>'''.encode()
                self.send_response(200)
                self.send_header('Content-Type', mime)
                self.send_header('Cache-Control', 'max-age=3600')
                self.end_headers()
                self.wfile.write(body if isinstance(body, bytes) else json.dumps(body).encode())
        with serving(ThreadingHTTPServer(('127.0.0.1', 0), App)) as port:
            api = Client(f'http://127.0.0.1:{port}', None, 5)
            api.opener = build_opener(ProxyHandler({}))
            api.authorization = lambda: 'fixture'
            try:
                with probe.watch(api, 'owner', {'s':'b'}, data['bait']) as events:
                    with probe.browser(api.base, mobile=False, offline=True, ready_selector='.running-worker-row') as ui:
                        ui.wait('ready')
                        facts = probe.facts(api, 's', data['bait'])
                        self.assertEqual(len(facts['events']), 101)
                        self.assertIn(meta['V.png']['sha256'], facts['hashes'])
                        self.assertIn(meta['2001']['sha256'], facts['hashes'])
                        capture = ui.compare()
                        self.assertGreaterEqual(len(capture['frames']), 2)
                        for key in ('workers', 'tabs', 'unread'):
                            self.assertEqual(capture['before'][key], 1)
                        self.assertEqual(capture['after']['workers'], 0)
                        self.assertTrue(probe.checkpoint(self.root, events, facts, capture, 4))
                        self.assertEqual(probe.read(self.root/'checks.jsonl')[0]['jumps'],
                                         dict(link04='PASS'))
                        self.assertFalse(probe.checkpoint(self.root, events, facts, capture, 10))
                        self.assertEqual(probe.read(self.root/'checks.jsonl')[-1]['jumps'],
                                         dict(search_zh='PASS', search_en='PASS'))
                        capture['jumps'][0]['to'] = digest(b'T-999')
                        self.assertFalse(probe.checkpoint(self.root, events, facts, capture, 9))
                        self.assertEqual(probe.read(self.root/'checks.jsonl')[-1]['jumps']['link09'], 'FAIL')
            finally:
                closed.set()
        folder = self.root / 'first-failure'
        for name in ('deviation.json', 'api-state.json', 'dom-diff.json', 'ui-before-reload.png', 'ui-after-reload.png',
                     'proxy-calls.jsonl', 'sse-window.jsonl'):
            self.assertNotIn(b'private-output', (folder / name).read_bytes())
        self.assertEqual(json.loads((folder/'deviation.json').read_text())['step'], 4)
        self.assertEqual(len((folder/'sse-window.jsonl').read_text().splitlines()), 1)
        self.assertIn('/tasks?task_id=t&before_card=2', paths)
        self.assertTrue({'tabs','workers','unread'} <= set(json.loads((folder/'dom-diff.json').read_text())['changed']))
        self.assertNotIn(b'private-output', b''.join(p.read_bytes() for p in self.root.rglob('*') if p.is_file()))
        self.assertEqual(paths[0], '/notifications/stream')
