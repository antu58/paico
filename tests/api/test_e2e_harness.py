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

from api import runner
from api.common import API, Check, Client, Fixture, Partial, require, uid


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
        elif path == f'/secrets/{state.key}/reveal':
            status, data = 200, {'value': state.canary}
        elif path == '/cloud/agents':
            execution = state.changes[-1]['exec'] if state.changes else None
            status, data = 200, {'chat': state.old, 'chat_inherited': True, 'exec': execution or state.old,
                                 'exec_inherited': execution is None,
                                 'accounts': [{'id': 'oauth_google', 'status': 'ready'}]}
        elif path == '/cloud/agents?account_id=oauth_google':
            status, data = 200, {'id': 'oauth_google', 'models': [{'id': state.new['model']}]}
        elif path == '/bots/' + state.bot and self.command in ('GET', 'PATCH'):
            if self.command == 'PATCH':
                payload = json.loads(body)
                if set(payload) != {'chat'}:
                    self.send_error(400)
                    return
                state.bot_choice = payload['chat']
            status, data = 200, {'id': state.bot, 'chat': state.bot_choice}
        elif path == '/cloud/preferences':
            state.changes.append(json.loads(body))
            status, data = 204, None
        elif path == '/bots' and self.command == 'POST':
            status, data = 201, {'id': state.bot}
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
        elif path == '/secrets' and self.command == 'GET':
            status, data = 200, [{'handle': state.tag, 'id': state.key}, {'handle': uid(), 'id': uid()}]
        elif self.command == 'DELETE':
            status = 204
        elif path == '/redirect':
            status = 307
        elif path == '/sessions/' + state.sid + '/messages':
            status, data = 200, {'items': state.messages}
        elif path == '/workers/' + state.key:
            status, data = 409, {'code': 'NODE_OFFLINE'}
        self.send_response(status)
        if path.endswith('/reveal') and state.no_store:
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
        env = patch.dict(os.environ, {'NO_PROXY': '*'}, clear=True)
        env.start()
        self.addCleanup(env.stop)
        s = self.server = HTTPServer(('localhost', 0), Handler)
        s.pat, s.issued, s.canary = uid(), uid(), uid()
        s.bot, s.sid, s.rule, s.key, s.tag = uid(), uid(), uid(), uid(), uid()
        s.calls, s.changes, s.tasks = [], [], []
        s.hook, s.no_store = uid(), True
        s.old = {'account_id': 'oauth_anthropic', 'model': 'old'}
        s.new = {'account_id': 'oauth_google', 'model': 'new'}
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

    def test_platform_pi_checks_terminal_route_and_result(self):
        f = Mock()
        f.api.get.return_value = {'exec': self.server.old}
        f.bot.return_value = self.server.bot
        ack = dict(worker_id=uid(), bot_id=self.server.bot, engine='pi', node_id='cloud', model='old')
        f.api.post.return_value = ack
        f.terminal.return_value = dict(ack, log_summary='13631')
        runner.platform.pi_worker(f)
        for fault in ({'engine': 'agy'}, {'model': 'different'}, {'log_summary': ''}):
            with patch.dict(f.terminal.return_value, fault), self.assertRaises(Check):
                runner.platform.pi_worker(f)

    def test_platform_pool_rejects_private_fields_even_without_values(self):
        f = Mock()
        choice = self.server.new
        account = dict(id=choice['account_id'], status='ready', provider='google',
                       kind='oauth_google', display_name='Google')
        thinking = dict(state='provider_default')
        summary = dict(status='ready', inherited=True, account_id=account['id'], source_kind=account['kind'],
                       source_display_name='Google', model=choice['model'], thinking=thinking)
        view = dict(accounts=[account], chat=choice, exec=choice, chat_inherited=True, exec_inherited=True,
                    default_exec=choice, catalog_revision='fixture', effective_chat=summary,
                    effective_exec=summary, effective_default_exec=summary)
        models = dict(id=account['id'], models=[dict(id=choice['model'], chat_thinking=thinking, exec_thinking=thinking)])
        for field in ('', 'quota', 'used_percent', 'api_key'):
            f.api.call.side_effect = [None, view, view, models]
            if not field:
                runner.platform.public_pool(f)
            else:
                with patch.dict(account, {field: None}), self.assertRaises(Check):
                    runner.platform.public_pool(f)
        f.api.call.side_effect = [None, dict(view, chat_inherited=False)]
        with self.assertRaises(Check):
            runner.platform.public_pool(f)
        f.api.call.side_effect = None
        f.api.call.return_value = view
        account['quota'] = {'windows': [{'name': '5小时窗口', 'used_percent': 0}]}
        with patch.object(runner.platform, 'credential', return_value=uid()):
            runner.platform.admin_pool(f)
            account['quota']['windows'][0]['used_percent'] = 101
            with self.assertRaises(Check):
                runner.platform.admin_pool(f)

    def test_platform_usage_totals_and_missing_data(self):
        check = runner.platform.check_usage
        self.assertEqual(check({'bots': [], 'nodes': []}), 0)
        with self.assertRaises(Check):
            check({'bots': [], 'nodes': [], 'total_tokens': 0})
        model = dict(series='GPT', model='sample', total_tokens=9)
        group = dict(id=uid(), models=[model], total_tokens=9)
        view = dict(bots=[group], nodes=[group], input_tokens=17, output_tokens=1, total_tokens=18)
        self.assertEqual(check(view), 18)
        for obj, change in ((model, {'cache': 3}), (group, {'total_tokens': 8}), (view, {'input_tokens': 16})):
            with patch.dict(obj, change), self.assertRaises(Check):
                check(view)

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

    def test_platform_exec_and_pai_are_independent(self):
        s = self.server
        s.old['account_id'] = s.new['account_id']
        with patch.dict(os.environ, PAICO_E2E_ALLOW_DEFAULT='1'):
            status, _, note = runner.run_case(self.api, runner.platform.inheritance)
        self.assertEqual((status, note), ('PASS', ''))
        self.assertEqual(s.changes, [{'exec': s.new}, {'exec': None}])
        self.assertIsNone(s.bot_choice)

    def test_platform_refuses_personal_chat_before_any_write(self):
        f = Mock()
        choice = self.server.new
        f.api.get.return_value = dict(chat=choice, exec=choice, chat_inherited=False, exec_inherited=True,
                                      accounts=[dict(id=choice['account_id'], status='ready')])
        with self.assertRaises(Check):
            runner.platform.inheritance(f)
        f.api.call.assert_not_called()
        f.bot.assert_not_called()

    def test_platform_defaults_restored_on_failed_bot_write(self):
        api = Mock(target=None)
        choice = self.server.new
        view = dict(chat=choice, exec=choice, accounts=[dict(id=choice['account_id'], status='ready')],
                    chat_inherited=True, exec_inherited=True)
        override = dict(account_id=choice['account_id'], model='other')
        api.get.side_effect = [view, dict(models=[dict(id='other')]),
                               dict(view, exec=override, exec_inherited=False), view]
        api.call.side_effect = [None, Check('write failed'), None]
        with patch.object(Fixture, 'bot', return_value=uid()), patch.dict(os.environ, PAICO_E2E_ALLOW_DEFAULT='1'):
            status, _, note = runner.run_case(api, runner.platform.inheritance)
        self.assertEqual((status, note), ('FAIL', 'write failed'))
        api.call.assert_called_with('PATCH', '/cloud/preferences', {'exec': None}, (204,))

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

    def test_memory_upkeep_requires_committed_change(self):
        from api.memory.cases import upkeep_change
        f = Mock()
        for source, expected in [('chat', None), ('upkeep', 'now')]:
            f.api.get.return_value = {'memory_change': {'source': source, 'at': 'now'}}
            self.assertEqual(upkeep_change(f, 'pai'), expected)
            f.api.get.assert_called_with('/bots/pai/memory')

    def test_blocked_preflight_and_missing_measurement(self):
        with patch('socket.socket.connect', side_effect=AssertionError), \
                patch('api.common.external', side_effect=AssertionError):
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
            result = runner.execute(self.api, None, [('test', 'A', measure), ('test', 'B', independent)])
        self.assertEqual(result, 4)
        self.assertIn('| BLOCKED |', out.getvalue())
        self.assertIn('| PASS |', out.getvalue())

    def test_same_account_different_model_and_wrong_execution(self):
        s = self.server
        s.old['account_id'] = s.new['account_id']
        os.environ['PAICO_E2E_MODEL'] = 'new'
        with self.api.preferences('agy'):
            f = Fixture(self.api)
            f.bot()
            self.assertEqual(getattr(s, 'bot_choice', None), s.new)
            f.sessions[s.sid] = s.bot
            mid = uid()
            s.messages = [{'id': uid(), 'role': 'assistant', 'status': 'sent', 'reply_to_message_id': mid}]
            with self.assertRaisesRegex(Check, '实际模型'):
                f.reply(s.sid, mid)
        self.assertEqual(s.changes, [])
        os.environ['PAICO_E2E_MODEL'] = 'missing'
        with self.assertRaises(runner.Blocked), self.api.preferences(None):
            self.fail('未检查指定模型')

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
            with self.subTest(fault=fault), patch('api.skills.cases.uid', side_effect=['one', 'two']):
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
        with patch('api.chat.cases.external', return_value=page):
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

    def test_real_http_exchange_markdown_and_preferences(self):
        s = self.server
        os.environ['PAICO_E2E_ENGINE'] = 'agy'
        with patch.object(Client, 'configured', return_value=self.api):
            code, output = self.cli('--suite', 'ingress', '--case', 'I-5')
        self.assertEqual(code, 0, output)
        self.assertRegex(output, r'\| I-5 \| .* \| PASS \| \d+\.\d{3} \|')
        self.assertIn('PASS 1 · PARTIAL 0 · FAIL 0', output)
        self.assertEqual(s.calls.count(('POST', '/oauth2/token')), 1)
        self.assertEqual(s.bot_choice, s.new)
        self.assertEqual(s.changes, [])
        self.assertEqual(self.api.get('/cloud/agents')['chat'], s.old)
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
            self.assertEqual(runner.execute(self.api, 'agy', cases), 1)
            self.assertEqual(runner.execute(self.api, None, cases[-1:]), 3)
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
        f.handles.add(s.tag)
        project = uid()
        f.projects.add(project)
        hook = '/bots/' + s.bot + '/connectors/' + uid()
        f.defer(self.api.delete, hook)
        f.defer(self.api.get, '/failure')
        with self.assertRaises(Check):
            f.cleanup()
        self.assertEqual([p for m, p in s.calls if m == 'DELETE'],
                         [hook, '/schedules/' + s.rule, '/projects/' + project, '/secrets/' + s.key,
                          '/sessions/' + s.sid, '/bots/' + s.bot])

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

        def run(status='completed', source=a, first=prior, follow=batch + saved,
                initial=seed, alternate=prior, page=prior + saved, last=complete):
            f = Mock(sessions={})
            f.pair.return_value, f.bot.return_value, f.session.return_value = (a, origin), b, other
            f.until.side_effect = lambda fn, _: fn()
            link = dict(origin_session_id=origin, from_bot_id=a, to_bot_id=b,
                        target_session_id=sid, status=status)
            f.api.get.side_effect = [{'items': [link]}, {'items': [dict(id=sid, source_bot_id=source)]}]
            f.memory.side_effect = [initial, alternate, page, last]
            f.chat.side_effect = ['', first, follow]
            with patch.object(runner.memory, 'uid', side_effect=marks):
                runner.memory.collaboration(f)
            return f

        f = run()
        self.assertEqual(f.sessions, {sid: b})
        self.assertEqual([c.args[0] for c in f.chat.call_args_list], [other, sid, sid])
        write, first, second = [c.args[1] for c in f.chat.call_args_list]
        self.assertIn(prior, write)
        self.assertNotIn(prior, f.send.call_args.args[1] + first + second)
        self.assertNotIn(batch, second)
        self.assertNotIn(saved, second)
        for status in ('failed', 'canceled'):
            with self.assertRaisesRegex(Check, '委派失败'):
                run(status=status)
        for failure in [dict(source=b), dict(initial=''), dict(alternate=''), dict(first=''),
                        dict(page=prior), dict(page=saved + batch), dict(follow=saved), dict(follow=batch),
                        dict(last=complete + batch), dict(last=seed + prior + saved), dict(last=final)]:
            with self.subTest(case=list(failure)), self.assertRaises(Check):
                run(**failure)

    def test_m3_requires_both_complete_versions_and_withdrawal_without_observer(self):
        key, tail, new = uid(), uid()[:8], uid()[:8]
        page = f'- 发布约定 [id={key}]'
        for broken in (0, 1, 2, 3):
            f = Mock()
            f.pair.return_value = (uid(), uid())
            f.memory.side_effect = [page, page, '']
            f.chat.side_effect = [tail, '', new, '', '无。']

            def read(url):
                self.assertTrue(url.endswith('?entry_id=' + key))
                rev = f.api.get.call_count
                body = f.api.post.call_args.args[1]['content']
                if rev == 2:
                    body = body[:-8] + new
                if rev == broken:
                    body = body[:50] + body[51:]
                row = {'entry_id': key, 'revision': rev, 'body': body}
                return {'entries': [row] if rev < 3 or broken == 3 else []}

            f.api.get.side_effect = read
            with patch.object(runner.memory, 'uid', side_effect=[tail, new]):
                if broken:
                    with self.assertRaisesRegex(Check, '中段|撤回后'):
                        runner.memory.long_entry(f)
                else:
                    runner.memory.long_entry(f)
                    f.evidence.assert_not_called()

    def test_t10_rejects_leaked_title_or_hidden_403(self):
        f = Mock(projects=set(), tag=uid())
        sender, receiver, origin, target, task, project, mark = (uid() for _ in range(7))
        f.pair.return_value = sender, origin
        f.bot.return_value = receiver
        f.api.post.return_value = {'id': project, 'code': 'P-001'}
        f.api.get.return_value = {'bot_ids': [sender]}
        f.until.return_value = card = {'id': uid(), 'title': mark[:8], 'request_body': '计算',
                                      'result_summary': mark[:8] + ' 2627', 'target_session_id': target, 'task_id': uid()}
        f.workers.return_value = [{'node_id': 'cloud', 'project_id': project, 'task_id': task}]
        f.terminal.return_value = {'log_summary': '2627'}
        f.tasks.return_value = [{'id': task, 'project_id': project, 'bot_id': receiver}]
        sent, received = [['cards.send', 202]], [['tasks.create', 201], ['cards.send', 202], ['tasks.update', 403]]
        header = runner.tasks.sha256(('校验批次：' + mark[:8]).encode()).hexdigest()
        with patch.object(runner.tasks, 'uid', return_value=mark):
            with self.assertRaisesRegex(Check, '项目背景'):
                runner.tasks.project_handoff(f)
            card['title'] = '核对批次'
            f.evidence.return_value = None
            runner.tasks.project_handoff(f)
            f.evidence.side_effect = [[header], [sent, received]]
            with self.assertRaisesRegex(Check, '权限不符'):
                runner.tasks.project_handoff(f)

    def test_t11_requires_restricted_mask_and_successful_lookup(self):
        f = Mock(projects=set())
        f.pair.return_value = (uid(), uid())
        f.api.post.return_value = {'id': uid(), 'code': 'P-001'}
        f.chat.side_effect = lambda *_: f.api.post.call_args.args[1]['description']
        f.webhook.return_value = {'session_id': uid()}
        f.evidence.return_value = [[['projects.list', 403]]]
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

    def test_t9_requires_new_project_task_after_receipt_in_one_turn(self):
        f = Mock(tag=uid(), projects=set())
        a, b, sid, mid, turn, project, source, task, anchor = (uid() for _ in range(9))
        f.pair.return_value = (a, sid)
        f.bot.return_value = b
        f.api.post.return_value = {'id': project}
        f.send.return_value = {'message_id': mid}
        f.workers.return_value = [{'id': uid(), 'node_id': 'cloud', 'task_id': source}]
        f.terminal.return_value = {'log_summary': '2491'}
        f.cards.return_value = [{'reply_to_card_id': f.workers.return_value[0]['id'],
                                 'created_at': '2026-01-01T00:00:01+00:00'}]
        f.tasks.return_value = [{'id': source, 'closed_at': '2026-01-01T00:00:02+00:00'},
                                {'id': task, 'project_id': project}]
        card = {'origin_session_id': sid, 'from_bot_id': a, 'to_bot_id': b, 'status': 'completed',
                'origin_message_id': anchor, 'request_body': '2491', 'expect_reply': False,
                'task_id': task, 'project_id': project, 'created_at': '2026-01-01T00:00:03.12+00:00'}
        f.api.get.return_value = {'items': [card]}
        reply = {'role': 'assistant', 'id': uid(), 'turn_id': turn, 'content': '2491'}
        f.messages.return_value = [{'role': 'user', 'id': mid, 'turn_id': uid()}, reply,
                                   {'role': 'assistant', 'id': anchor, 'activity_turn_id': turn,
                                    'turn_id': None, 'content': ''}]
        f.until.side_effect = lambda fn, label: fn() or require(False, label)
        runner.tasks.receipt_handoff(f)
        self.assertEqual(f.projects, {project})
        f.send.assert_called_once()
        for field in ('pai:' + f.tag + 'B', 'project_id=' + project):
            self.assertIn(field, f.send.call_args.args[1])
        for row, change in [(card, {'task_id': source}), (card, {'project_id': uid()}),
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

    def test_s3_natural_handoff_rejects_unrelated_card(self):
        f, mid = Mock(tag=uid()), uid()
        f.pair.return_value = (uid(), self.server.sid)
        f.send.return_value = {'message_id': mid}
        f.messages.return_value = [{'id': mid, 'turn_id': uid()},
                                   {'activity_turn_id': uid(), 'secret_export_card': {'items': []}}]
        with patch.object(runner.secrets, 'create'), self.assertRaisesRegex(Check, '交接卡'):
            runner.secrets.handoff(f)
        f.send.assert_called_once_with(self.server.sid, f'把 {f.tag} 导出给我交接给同事')

    def test_reveal_checks_header_and_no_store(self):
        s, f = self.server, Fixture(self.api)
        runner.secrets.reveal(f, {'id': s.key}, s.canary)
        with self.assertRaisesRegex(Check, '原字解密不一致'):
            runner.secrets.reveal(f, {'id': s.key}, ' ' + s.canary + '\n')
        s.no_store = False
        with self.assertRaisesRegex(Check, 'no-store'):
            runner.secrets.reveal(f, {'id': s.key}, s.canary)
        with self.assertRaises(Check):
            runner.secrets.opaque({'nested': [s.canary]}, s.canary)

    def test_interrupt_also_restores_preferences(self):
        with self.assertRaises(KeyboardInterrupt):
            with self.api.preferences('agy'):
                raise KeyboardInterrupt
        self.assertIsNone(self.api.target)
        self.assertEqual(self.server.changes, [])
        self.assertEqual(self.api.get('/cloud/agents')['chat'], self.server.old)


if __name__ == '__main__':
    unittest.main()
