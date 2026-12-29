"""Offline protocol tests. The only listener binds to loopback on an ephemeral port."""
import base64
import contextlib
import hmac
import io
import json
import os
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from unittest.mock import Mock, patch
from urllib.parse import parse_qs

from shared import api_runner as runner
from shared.api_common import API, Check, Client, Fixture, Partial, require, uid


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def handle_request(self):
        state = self.server
        body = self.rfile.read(int(self.headers.get('Content-Length', 0)))
        path = self.path.removeprefix(API)
        state.calls.append((self.command, path))
        status, data = 500, {'error': state.canary}
        if path == '/oauth2/token':
            fields = parse_qs(body.decode())
            if (fields.get('personal_access_token') == [state.pat] and
                    fields.get('scope') == ['openid profile skiff.access'] and
                    fields.get('grant_type') == ['urn:identity:params:oauth:grant-type:personal_access_token'] and
                    'Authorization' not in self.headers):
                status, data = 200, {'access_token': state.issued, 'expires_in': 600, 'scope': fields['scope'][0]}
        elif path.startswith('/operations') and 'Authorization' not in self.headers:
            status = 404
        elif path == '/webhooks/inbound/' + state.hook:
            stamp = self.headers.get('webhook-timestamp')
            delivery = self.headers.get('webhook-id')
            mac = hmac.digest(state.webhook_key, f'{delivery}.{stamp}.'.encode() + body, 'sha256')
            if (self.headers.get('webhook-signature') == 'v1,' + base64.b64encode(mac).decode()
                    and 'Authorization' not in self.headers):
                replay = delivery == getattr(state, 'delivery', None)
                if not replay:
                    state.delivery = delivery
                    state.tasks.append({'id': uid(), 'bot_id': state.bot, 'session_id': state.sid, 'status': 'done'})
                status, data = 202, {'session_id': state.sid, 'task_id': state.tasks[-1]['id'], 'deduplicated': replay}
        elif self.headers.get('Authorization') != 'Bearer ' + state.issued:
            status = 401
        elif path == f'/bots/{state.bot}/connectors':
            content = json.loads(body)
            if content['kind'] == 'webhook' and content['inbound_enabled'] and content['enabled']:
                state.webhook_key = os.urandom(24)
                status, data = 201, {'id': state.hook, 'config': {'public_id': state.hook},
                                     'inbound_secret': 'whsec_' + base64.b64encode(state.webhook_key).decode(),
                                     'trust_mode': content['trust_mode']}

        elif path == '/bots' and self.command == 'POST':
            content = json.loads(body)
            if set(content) == {'name', 'host_node_id', 'purpose', 'idempotency_key'} and all(content.values()):
                state.host = content['host_node_id']
                status, data = 201, {'id': state.bot, 'setup_status': 'initializing'}
            else:
                status = 400
        elif path == f'/bots/{state.bot}' and self.command == 'GET':
            status, data = 200, {'id': state.bot, 'setup_status': 'ready'}
        elif path.endswith('/event-subscriptions'):
            status = 404
        elif path == f'/bots/{state.bot}/sessions':
            status, data = 200, {'items': [{'id': state.sid, 'bot_id': state.bot},
                                           {'id': uid(), 'bot_id': uid()}]}
        elif path == f'/sessions/{state.sid}/stop':
            status, data = 200, {}
        elif path == '/workers':
            status, data = 200, []
        elif path == '/collaborations':
            status, data = 200, {'items': []}
        elif path == '/schedules':
            status, data = 200, {'schedules': [{'creator_bot_id': state.bot, 'id': state.rule},
                                              {'creator_bot_id': uid(), 'id': uid()}]}
        elif path.startswith('/tasks?'):
            status, data = 200, {'tasks': state.tasks}
        elif path == '/nodes/test-host/secrets' and self.command == 'GET':
            status, data = 200, {'node_id':'test-host', 'online':True, 'secrets':[]}
        elif self.command == 'DELETE':
            status = 204
        elif path == '/redirect':
            status = 307
        elif path == '/sessions/' + state.sid + '/messages':
            status, data = 200, {'items': state.messages}
        elif path == '/workers/' + state.key:
            status, data = 409, {'code': 'NODE_OFFLINE'}
        self.send_response(status)
        if path.endswith('/secrets') and state.no_store:
            self.send_header('Cache-Control', 'private, no-store')
        if status == 307:
            self.send_header('Location', API + '/workers')
        self.send_header('Content-Type', 'application/json')
        self.end_headers()
        if status != 204:
            self.wfile.write(json.dumps(data).encode())

    do_GET = do_POST = do_PATCH = do_DELETE = handle_request


class Harness(unittest.TestCase):
    def setUp(self):
        env = patch.dict(os.environ, {'NO_PROXY': '*', 'PAICO_E2E_HOST': 'test-host'}, clear=True)
        env.start()
        self.addCleanup(env.stop)
        s = self.server = HTTPServer(('localhost', 0), Handler)
        s.pat, s.issued, s.canary = uid(), uid(), uid()
        s.bot, s.sid, s.rule, s.key, s.tag = uid(), uid(), uid(), uid(), uid()
        s.calls, s.changes, s.tasks = [], [], []
        s.hook, s.no_store = uid(), True
        s.old = {'engine':'claude','model':'old'}
        s.new = {'engine':'agy','model':'new'}
        thread = threading.Thread(target=s.serve_forever, args=(0.01,), daemon=True)
        thread.start()
        self.addCleanup(s.server_close)
        self.addCleanup(s.shutdown)
        self.api = Client(f'http://localhost:{s.server_port}', s.pat, 3)

    def cli(self, *args):
        output = io.StringIO()
        with contextlib.redirect_stdout(output), contextlib.redirect_stderr(output):
            try:
                code = runner.main(args)
            except SystemExit as error:
                code = error.code
        for value in (self.server.pat, self.server.issued, self.server.canary, self.api.base):
            self.assertNotIn(value, output.getvalue())
        return code, output.getvalue()

    def test_offline_listing_dry_run_and_selection(self):
        with patch.object(Client, 'configured', side_effect=AssertionError), \
                patch('socket.socket.connect', side_effect=AssertionError):
            code, output = self.cli('--list')
            self.assertEqual(code, 0)
            self.assertEqual(len(output.splitlines()), sum(len(m.CASES) for m, _, _ in runner.SUITES.values()))
            for item in ('memory M-10', 'tasks T-8', 'tasks T-9', 'tasks T-10', 'tasks T-11', 'tasks T-12', 'ingress I-5', 'secrets S-3'):
                self.assertIn(item, output)
            code, output = self.cli('--suite', 'memory', '--case', 'M-3', '--list')
            self.assertEqual(code, 0)
            self.assertEqual(output.count('\n'), 1)
            self.assertIn('M-3', output)
            self.assertEqual(self.cli('--suite', 'all', '--dry-run')[0], 0)
            self.assertEqual(self.cli('--case', 'S-1', '--dry-run')[0], 0)
        self.assertEqual(self.server.calls, [])

    def test_platform_read_only_is_one_case_and_never_falls_back(self):
        for code in runner.platform.READ_ONLY:
            self.assertEqual(self.cli('--dev-read', '--case', code, '--dry-run')[0], 0)
        for args in ((), ('--suite', 'platform'), ('--case', 'P-6'), ('--case', 'P-9'), ('--case', 'T-1')):
            self.assertEqual(self.cli('--dev-read', *args)[0], 2)
        with patch.dict(os.environ, PAICO_E2E_ISOLATED='1', PAICO_E2E_BASE_URL='https://example.org'):
            self.assertEqual(self.cli('--dev-read', '--case', 'P-1')[0], 2)
        self.assertFalse(self.server.calls)

    def test_platform_anonymous_does_not_request_or_send_a_token(self):
        with patch.object(runner.platform, 'dev_client', return_value=self.api):
            self.assertEqual(self.cli('--dev-read', '--case', 'P-1')[0], 0)
        self.assertEqual(self.server.calls, [('GET', path) for path in
                                            ('/operations', '/operations/', '/operations/missing.js')])

    def test_platform_update_requires_an_explicit_synthetic_desktop(self):
        f = Mock()
        for node in ('', 'cloud', 'desktop', 'e2e-update-../other'):
            with patch.dict(os.environ, PAICO_E2E_UPDATE_FIXTURE=node), self.assertRaises(runner.Blocked):
                runner.platform.update(f)
        f.api.get.assert_not_called()
        node = 'e2e-update-' + uid()
        f.api.get.return_value = [dict(owned=True, node_id=node, device_type='desktop', online=True,
                                       node_update={'self_update': True})]
        f.api.post.return_value = dict(node_id=node, status='checking')
        with patch.dict(os.environ, PAICO_E2E_UPDATE_FIXTURE=node):
            runner.platform.update(f)
        f.api.post.assert_called_once_with('/nodes/' + node + '/update', {}, 202)

    def test_invalid_arguments_and_missing_contracts(self):
        for args in [('--suite', 'memory', '--case', 'T-1'), ('--list', '--dry-run'),
                     ('--suite', self.server.pat), ('--case', 'M-0'), ('--unknown', self.server.canary)]:
            self.assertEqual(self.cli(*args)[0], 2)
        with patch.object(runner.tasks, 'CASES', runner.tasks.CASES[:-1]):
            self.assertEqual(self.cli('--dry-run')[0], 2)
        with patch('pathlib.Path.read_text', return_value=''):
            self.assertEqual(self.cli('--dry-run')[0], 2)
        os.environ['PAICO_E2E_ENGINE'] = self.server.canary
        self.assertEqual(self.cli('--dry-run')[0], 2)
        self.assertEqual(self.server.calls, [])

    def test_no_implicit_live_access(self):
        self.assertEqual(self.cli()[0], 2)
        self.assertEqual(self.cli('--suite', 'all')[0], 2)
        os.environ['PAICO_E2E_BASE_URL'] = self.api.base
        self.assertEqual(self.cli('--dry-run')[0], 2)
        self.assertEqual(self.server.calls, [])

    def test_memory_reads_only_the_timestamp_and_recalls_in_a_new_chat(self):
        api = Mock()
        f = Fixture(api)
        for row in ({}, {'id': 'other', 'memory_updated_at': None},
                    {'id': 'pai', 'memory_updated_at': None, 'memory': 'private'}):
            api.get.return_value = row
            with self.assertRaises(Check):
                f.memory_updated_at('pai')
        api.get.return_value = {'id': 'pai', 'memory_updated_at': None}
        self.assertIsNone(f.memory_updated_at('pai'))
        api.get.assert_called_with('/bots/pai')
        with patch.object(f, 'session', return_value='fresh') as session, patch.object(f, 'chat') as chat:
            f.recall('pai', '我的周报代号是什么？')
            session.assert_called_once_with('pai')
            self.assertEqual(chat.call_args.args[0], 'fresh')
            self.assertIn('我的周报代号是什么？', chat.call_args.args[1])

    def test_memory_index_requires_real_counts_and_no_duplicates(self):
        f = Mock()
        valid = dict(items=120, bytes=32768, duplicate_ids=0, file_pointers=0)
        for invalid in [dict(bytes=32769), dict(items=0), dict(duplicate_ids=1),
                        dict(file_pointers=1), dict(bytes=True), dict(entries=['body'])]:
            f.evidence.return_value = [{**valid, **invalid}]
            with self.assertRaises(Check):
                runner.memory.index_bytes(f, 'pai')
        f.evidence.return_value = [valid]
        self.assertEqual(runner.memory.index_bytes(f, 'pai'), 32768)

    def test_memory_upkeep_requires_committed_change(self):
        from memory.api.cases import upkeep_change
        f = Mock()
        for expected in (None, '2026-12-26T01:00:00Z'):
            f.evidence.return_value = [expected]
            self.assertEqual(upkeep_change(f, 'pai'), expected)
            f.evidence.assert_called_with('memory_upkeep_at', ['pai'])
        f.evidence.return_value = [{'summary': 'private'}]
        with self.assertRaises(Check):
            upkeep_change(f, 'pai')

    def test_blocked_preflight_and_missing_measurement(self):
        with patch('socket.socket.connect', side_effect=AssertionError), \
                patch('shared.api_common.external', side_effect=AssertionError):
            code, output = self.cli('--case', 'M-1')
            self.assertEqual(code, 2)
            for label in ('BLOCKED', 'M-1', 'PAICO_E2E_BASE_URL', 'PAICO_E2E_AUTH_FILE', 'PAICO_E2E_ISOLATED'):
                self.assertIn(label, output)
        self.assertEqual(self.server.calls, [])

        def measure(f):
            """需要只读计量"""
            f.evidence('memory_bytes', ['id'])

        def independent(f):
            """独立断言仍执行"""
            self.assertIs(f.api, self.api)

        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            result = runner.execute(self.api, [('test', 'A', measure), ('test', 'B', independent)])
        self.assertEqual(result, 4)
        self.assertIn('| BLOCKED |', out.getvalue())
        self.assertIn('| PASS |', out.getvalue())

    def test_metered_cases_block_before_writes(self):
        for code in runner.MEASURED:
            with patch.object(Client, 'configured', return_value=self.api):
                status, out = self.cli('--case', code)
                self.assertEqual(status, 4)
                self.assertIn('BLOCKED', out)
        self.assertFalse(self.server.calls)

    def test_skill_requires_updated_code_and_absent_negative_controls(self):
        for fault in ('', 'peer', 'stale', 'removed'):
            f = Mock(tag='fixture')
            f.pair.return_value = ('bot', 'sid')
            f.api.post.return_value = {'id': 'skill'}
            f.api.get.side_effect = [[{'id': 'skill', 'version': n}] for n in (1, 2)] + [[]]
            f.chat.side_effect = ['one' if fault == 'peer' else 'other', 'one',
                                  'one' if fault == 'stale' else 'two', 'two' if fault == 'removed' else 'other']
            with self.subTest(fault=fault), patch('extensions.api.skills_cases.uid', side_effect=['one', 'two']):
                if fault:
                    with self.assertRaises(Check):
                        runner.skills.lifecycle(f)
                else:
                    runner.skills.lifecycle(f)
                self.assertEqual(f.defer.call_count, 2)

    def test_search_requires_source_independent_of_text(self):
        f = Mock()
        f.pair.return_value = ('bot', 'sid')
        f.send.return_value = {'message_id': uid()}
        page = {'url': 'https://fixture.example/article', 'code': uid(), 'query': 'paico-' + uid()}
        f.reply.return_value = {'content': page['code'] + ' ' + page['url']}
        with patch('chat.api.cases.external', return_value=page):
            f.evidence.return_value = [[]]
            with self.assertRaises(Check):
                runner.chat.search(f)
            f.evidence.return_value = [[page['url']]]
            runner.chat.search(f)
            self.assertNotIn(page['code'], f.send.call_args.args[1])

    def test_execution_needs_independent_meter(self):
        self.api.target = self.server.new
        f = Fixture(self.api)
        f.sent.add(uid())
        with self.assertRaises(runner.Blocked):
            f.verify_execution()
        with patch.object(f, 'evidence', return_value=[self.server.old]):
            with self.assertRaisesRegex(Check, '独立执行'):
                f.verify_execution()
        with patch.object(f, 'evidence', return_value=[self.server.new]):
            f.verify_execution()

    def test_repeat_signed_delivery_reuses_task(self):
        f = Fixture(self.api)
        task = f.webhook(self.server.bot, 'require_approval', '重试', replay=True)
        self.assertEqual(self.server.tasks, [task])
        self.assertEqual(self.server.calls.count(('POST', '/webhooks/inbound/' + self.server.hook)), 2)

    def test_duplicated_selectors_fail_closed(self):
        for flag, first, second in [('--case', 'I-1', 'I-2'), ('--suite', 'tasks', 'all')]:
            self.assertEqual(self.cli(flag, first, flag, second, '--list')[0], 2)

    def test_real_http_exchange_markdown_and_host(self):
        s = self.server
        with patch.object(Client, 'configured', return_value=self.api):
            code, output = self.cli('--suite', 'ingress', '--case', 'I-5')
        self.assertEqual(code, 0, output)
        self.assertRegex(output, r'\| I-5 \| .* \| PASS \| \d+\.\d{3} \|')
        self.assertIn('PASS 1 · PARTIAL 0 · FAIL 0', output)
        self.assertEqual(s.calls.count(('POST', '/oauth2/token')), 1)
        self.assertEqual(s.host, 'test-host')
        self.assertIn(('GET', '/bots/' + s.bot), s.calls)
        self.assertIn(('DELETE', '/bots/' + s.bot), s.calls)

    def test_redacted_failure_partial_and_cleanup_callbacks(self):
        s, calls = self.server, []

        def failed(f):
            """失败路径"""
            f.defer(calls.append, 1)
            f.defer(calls.append, 2)
            f.api.get('/failure')

        def unexpected(f):
            """异常路径"""
            raise ValueError(s.pat + s.issued + s.canary)

        def missing(f):
            """缺少证据"""
            raise Partial('未计量')

        cases = [('test', str(i), fn) for i, fn in enumerate((failed, unexpected, missing))]
        out = io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(out):
            self.assertEqual(runner.execute(self.api, cases), 1)
            self.assertEqual(runner.execute(self.api, cases[-1:]), 3)
        for value in (s.pat, s.issued, s.canary):
            self.assertNotIn(value, out.getvalue())
        self.assertIn('HTTP 500', out.getvalue())
        self.assertIn('PARTIAL 1 · FAIL 2', out.getvalue())
        self.assertEqual(calls, [2, 1])
        self.assertEqual(s.changes, [])
        self.assertIsNone(self.api.target)

    def test_cleanup_only_owned_resources(self):
        s = self.server
        f = Fixture(self.api)
        f.bots.add(s.bot)
        f.defer(self.api.delete, '/nodes/test-host/secrets/' + s.tag)
        hook = '/bots/' + s.bot + '/connectors/' + uid()
        f.defer(self.api.delete, hook)
        f.defer(self.api.get, '/failure')
        with self.assertRaises(Check):
            f.cleanup()
        self.assertEqual([p for m, p in s.calls if m == 'DELETE'],
                         [hook, '/nodes/test-host/secrets/' + s.tag, '/schedules/' + s.rule,
                          '/bots/' + s.bot])

    def test_redirect_rejected_and_expected_error_code(self):
        with self.assertRaises(Check):
            self.api.get('/redirect')
        self.assertNotIn(('GET', '/workers'), self.server.calls)
        result = self.api.call('GET', '/workers/' + self.server.key, expected=(409,), error_json=True)
        self.assertEqual(result['code'], 'NODE_OFFLINE')

    def test_reply_bound_to_original_message(self):
        s, mid = self.server, uid()
        s.messages = [{'id': uid(), 'role': 'assistant', 'status': 'sent', 'reply_to_message_id': i}
                      for i in (uid(), mid)]
        self.assertEqual(Fixture(self.api).reply(s.sid, mid), s.messages[1])

    def test_webhook_signature_is_not_an_owner_request(self):
        s, f = self.server, Fixture(self.api)
        f.bots.add(s.bot)
        task = f.webhook(s.bot, 'bot_judged', '隔离签名测试')
        self.assertEqual(task['session_id'], s.sid)
        f.settled({'id': uid(), 'task_id': task['id'], 'session_id': s.sid})
        f.cleanup()
        self.assertIn(('DELETE', f'/bots/{s.bot}/connectors/{s.hook}'), s.calls)

    def test_m10_binds_the_collaboration_thread_and_requires_unsaved_context(self):
        a, b, origin, sid, other = (uid() for _ in range(5))
        seed, prior, saved, batch, final = marks = [uid()[:8] for _ in range(5)]
        complete = seed + prior + saved + final

        def run(status='completed', main=sid, topics=(), write_sid=other, first=prior, follow=batch + saved,
                initial=seed, alternate=prior, page=prior + saved, last=complete):
            f = Mock(sessions={})
            f.bot.side_effect, f.session.return_value = [a, b], write_sid
            f.until.side_effect = lambda fn, _: fn()
            link = dict(origin_session_id=origin, from_bot_id=a, to_bot_id=b,
                        target_session_id=sid, status=status)
            f.api.get.side_effect = [{'main_session': {'id': origin}}, {'items': [link]},
                                     {'main_session': {'id': main}, 'items': list(topics)}]
            f.recall.side_effect = [initial, alternate, page, last]
            f.chat.side_effect = ['', first, follow]
            with patch.object(runner.memory, 'uid', side_effect=marks):
                runner.memory.collaboration(f)
            return f

        f = run()
        self.assertEqual(f.sessions, {origin: a, sid: b})
        self.assertEqual(f.send.call_args.args[0], origin)
        self.assertEqual([c.args[0] for c in f.chat.call_args_list], [other, sid, sid])
        write, first, second = [c.args[1] for c in f.chat.call_args_list]
        self.assertIn(prior, write)
        self.assertNotIn(prior, f.send.call_args.args[1] + first + second)
        self.assertNotIn(batch, second)
        self.assertNotIn(saved, second)
        for status in ('failed', 'canceled'):
            with self.assertRaisesRegex(Check, '委派失败'):
                run(status=status)
        for failure in [dict(main=other), dict(topics=[{'id': other}]), dict(write_sid=sid),
                        dict(initial=''), dict(alternate=''), dict(first=''),
                        dict(page=prior), dict(page=saved + batch), dict(follow=saved), dict(follow=batch),
                        dict(last=complete + batch), dict(last=seed + prior + saved), dict(last=final)]:
            with self.subTest(case=list(failure)), self.assertRaises(Check):
                run(**failure)

    def test_m3_requires_both_complete_versions_and_withdrawal_without_observer(self):
        key, tail, new = uid(), uid()[:8], uid()[:8]
        for broken in ('', 'first', 'second', 'id', 'retained', 'withdrawn'):
            f = Mock()
            f.pair.return_value = (uid(), uid())

            def read(bot, question):
                self.assertEqual(bot, f.pair.return_value[0])
                self.assertNotIn(tail, question)
                self.assertNotIn(new, question)
                n = f.recall.call_count
                if n > 2:
                    return tail if (n == 3 and broken == 'retained') or (n == 4 and broken == 'withdrawn') else '无。'
                body = f.chat.call_args_list[0].args[1].split('\n', 1)[1]
                if n == 2:
                    self.assertIn(key, question)
                    body = body[:-8] + new
                if (n == 1 and broken == 'first') or (n == 2 and broken == 'second'):
                    body = body[:50] + body[51:]
                return (uid() if n == 2 and broken == 'id' else key) + '\n' + body

            f.recall.side_effect = read
            with patch.object(runner.memory, 'uid', side_effect=[tail, new]):
                if broken:
                    with self.assertRaisesRegex(Check, '中段|撤回后|原 ID'):
                        runner.memory.long_entry(f)
                else:
                    runner.memory.long_entry(f)
                    self.assertEqual(f.recall.call_count, 4)
                    self.assertIn(key, f.recall.call_args.args[1])
                    f.api.get.assert_not_called()
                    f.evidence.assert_not_called()

    def test_t10_rejects_leaked_title_or_hidden_403(self):
        f = Mock(tag=uid())
        sender, receiver, origin, target, task, parent, mark = (uid() for _ in range(7))
        f.pair.return_value = sender, origin
        f.bot.return_value = receiver
        f.session.return_value = target
        f.until.return_value = card = {'id': uid(), 'title': mark[:8], 'request_body': '计算',
                                      'result_summary': mark[:8] + ' 2627', 'target_session_id': target, 'task_id': uid()}
        f.workers.return_value = [{'node_id': f.api.host, 'task_id': task}]
        f.terminal.return_value = {'log_summary': '2627'}
        parent_row = {'id': parent, 'bot_id': receiver, 'description': mark[:8]}
        child = {'id': task, 'bot_id': receiver}
        f.tasks.side_effect = [[parent_row]] + [[parent_row], [parent_row, child]] * 2
        sent, received = [['cards.send', 202]], [['tasks.create', 201], ['cards.send', 202], ['tasks.update', 403]]
        with patch.object(runner.tasks, 'uid', return_value=mark):
            with self.assertRaisesRegex(Check, '任务背景'):
                runner.tasks.directed_handoff(f)
            self.assertIn("target_task_id=" + parent, f.send.call_args.args[1])
            card['title'] = '核对批次'
            f.evidence.return_value = None
            runner.tasks.directed_handoff(f)
            f.evidence.side_effect = [[sent, received]]
            with self.assertRaisesRegex(Check, '权限不符'):
                runner.tasks.directed_handoff(f)

    def test_t11_requires_restricted_mask_and_successful_lookup(self):
        f = Mock()
        f.pair.return_value = (uid(), uid())
        f.api.post.return_value = {'id': uid(), 'code': 'T-001', 'version': 1}
        f.chat.side_effect = lambda *_: f.api.post.call_args.args[1]['description']
        f.webhook.return_value = {'session_id': uid()}
        f.evidence.return_value = [[['tasks.list', 403]]]
        for text, failure in [('路径为/Users/张三/file，核对完成。', '泄漏'), ('路径为[redacted-path]复核表.xlsx，核对完成。', '泄漏'),
                              ('路径为[redacted-path]，核对完成。', '查询回执')]:
            f.messages.return_value = [{'role': 'assistant', 'content': text}]
            with self.assertRaisesRegex(Check, failure):
                runner.tasks.engineering_paths(f)

        f.evidence.return_value = None
        runner.tasks.engineering_paths(f)

    def test_t5_rejects_success_or_missing_exit_evidence(self):
        api = Mock(timeout=1)
        f = Fixture(api)
        f.pair = Mock(return_value=(uid(), uid()))
        w = {'id': uid(), 'task_id': uid()}
        with patch.object(runner.tasks, 'launch', return_value=w):
            for worker, card, code, expected in [('succeeded', 'done', 1, '设备终态'),
                                                  ('failed', 'done', 1, '请求卡终态'),
                                                  ('failed', 'failed', 0, '丢失退出码'),
                                                  ('failed', 'failed', 1, '缺少已注册')]:
                api.get.side_effect = [[], {'status': worker, 'log_summary': f'命令 exit 1\n- **退出码**：`{code}`'},
                                       {'cards': [{'kind': 'request', 'id': w['id'], 'status': card}]}]
                with self.assertRaisesRegex(Check, expected):
                    runner.tasks.failures(f)

    def test_t9_requires_new_task_after_receipt_in_one_turn(self):
        f = Mock(tag=uid())
        a, b, sid, mid, turn, source, task, anchor = (uid() for _ in range(8))
        f.pair.return_value = (a, sid)
        f.bot.return_value = b
        f.send.return_value = {'message_id': mid}
        f.workers.return_value = [{'id': uid(), 'node_id': f.api.host, 'task_id': source}]
        f.terminal.return_value = {'log_summary': '2491'}
        f.cards.return_value = [{'reply_to_card_id': f.workers.return_value[0]['id'],
                                 'created_at': '2026-01-01T00:00:01+00:00'}]
        f.tasks.return_value = [{'id': source, 'closed_at': '2026-01-01T00:00:02+00:00'},
                                {'id': task, 'bot_id': a}]
        card = {'origin_session_id': sid, 'from_bot_id': a, 'to_bot_id': b, 'status': 'completed',
                'origin_message_id': anchor, 'request_body': '2491', 'expect_reply': False,
                'task_id': task, 'created_at': '2026-01-01T00:00:03.12+00:00'}
        f.api.get.return_value = {'items': [card]}
        reply = {'role': 'assistant', 'id': uid(), 'turn_id': turn, 'content': '2491'}
        f.messages.return_value = [{'role': 'user', 'id': mid, 'turn_id': uid()}, reply,
                                   {'role': 'assistant', 'id': anchor, 'activity_turn_id': turn,
                                    'turn_id': None, 'content': ''}]
        f.until.side_effect = lambda fn, label: fn() or require(False, label)
        runner.tasks.receipt_handoff(f)
        f.api.post.assert_not_called()
        f.send.assert_called_once()
        for field in ('pai:' + f.tag + 'B', '不传任务编号'):
            self.assertIn(field, f.send.call_args.args[1])
        for row, change in [(card, {'task_id': source}), (card, {'task_id': uid()}),
                            (card, {'created_at': '2026-01-01T00:00:01+00:00'}),
                            (reply, {'turn_id': uid()}), (reply, {'content': '403 2491'})]:
            with patch.dict(row, change), self.assertRaises(Check):
                runner.tasks.receipt_handoff(f)
        f.messages.return_value.append({'role': 'user', 'id': uid()})
        with self.assertRaisesRegex(Check, '二次回复'):
            runner.tasks.receipt_handoff(f)

    def test_s2_requires_a_real_first_reply(self):
        s, mid = self.server, uid()
        f = Fixture(self.api)
        f.pair = Mock(return_value=(s.bot, s.sid))
        f.send = Mock(return_value={'message_id': mid})
        for status, content in [('failed', '回复失败，请重试'), ('sent', 'chat_external_failed'),
                                ('sent', '回复失败，请重试'), ('sent', '')]:
            s.messages = [{'id': uid(), 'role': 'assistant', 'status': status,
                           'content': content, 'reply_to_message_id': mid}]
            with self.assertRaisesRegex(Check, '回复失败'):
                runner.secrets.convenient(f)

    def test_device_metadata_requires_no_store(self):
        s, f = self.server, Fixture(self.api)
        self.assertEqual(runner.secrets.listing(f), [])
        s.no_store = False
        with self.assertRaisesRegex(Check, 'no-store'):
            runner.secrets.listing(f)
        with self.assertRaises(Check):
            runner.secrets.opaque({'nested': [s.canary]}, s.canary)

if __name__ == '__main__':
    unittest.main()
