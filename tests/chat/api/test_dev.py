"""No external config, services or model calls."""
import contextlib
import io
import json
import os
import unittest
from unittest.mock import Mock, call, patch

from chat.api import verify
from shared.api_common import Blocked, Check, uid


class Dev(unittest.TestCase):
    def setUp(self):
        self.base = 'https://fixture.example'
        self.config = dict(account='test', origin=self.base, resource=self.base + '/api/skiff',
                           client_id='skiff-client', scope='openid profile skiff.access', personal_access_token=uid())
        self.env = patch.dict(os.environ, clear=True, PAICO_E2E_BASE_URL=self.base, PAICO_DEV_ACCOUNT='test',
                              PAICO_E2E_AUTH_FILE='unused', PAICO_E2E_ENGINE='agy', PAICO_E2E_MODEL='model')
        self.env.start()
        self.addCleanup(self.env.stop)

    def test_reject_before_exchange(self):
        with patch.object(verify, 'external') as source, patch.object(verify.Client, 'open') as send:
            for key in ('origin', 'resource', 'client_id', 'scope', 'account'):
                source.return_value = dict(self.config, **{key: 'wrong'})
                with self.subTest(key=key), self.assertRaises(Check):
                    verify.connect()
            send.assert_not_called()

    def test_two_audiences(self):
        doc = dict(issuer=self.base, token_endpoint=self.base + '/oauth2/token',
                   userinfo_endpoint=self.base + '/oauth2/userinfo')
        for change in ('issuer', 'endpoint', 'scope', 'business', 'subject', None):
            responses = [dict(doc), dict(scope='openid profile', access_token=uid()), dict(sub='A'),
                         dict(expires_in=300, access_token=uid(), scope=self.config['scope']), dict(subject='A', user_id='user')]
            if change in ('issuer', 'endpoint'):
                responses[0]['issuer' if change == 'issuer' else 'token_endpoint'] = 'https://wrong.example'
            if change == 'scope':
                responses[1]['scope'] += ' extra'
            if change == 'business':
                responses[3]['scope'] += ' extra'
            if change == 'subject':
                responses[-1]['subject'] = 'B'
            with self.subTest(change=change), patch.object(verify, 'external', return_value=self.config), \
                    patch.object(verify.Client, 'open', side_effect=[io.StringIO(json.dumps(r)) for r in responses]) as send:
                if change:
                    with self.assertRaises(Check):
                        verify.connect()
                    self.assertEqual(send.call_count, {'subject': 5, 'scope': 2, 'business': 4}.get(change, 1))
                else:
                    self.assertEqual(verify.connect()[1], 'agy')
                    self.assertEqual(send.call_count, 5)

    def test_only_explicit_single_case(self):
        api = Mock()
        with contextlib.redirect_stdout(io.StringIO()), patch.object(verify, 'connect') as connect:
            for args in ([], [''], ['all'], ['ask', 'ask']):
                self.assertEqual(verify.main(args), 2)
            connect.assert_not_called()
        for case in ('ask', 'reply', 'memory', 'skill', 'web', 'mcp'):
            with self.assertRaises(Blocked):
                verify.smoke(api, case)
        with patch.dict(os.environ, PAICO_DEV_ALLOW='mcp'), self.assertRaises(Blocked):
            verify.smoke(api, 'mcp')
        self.assertFalse(api.mock_calls)

    def test_reply_rejects_duplicate_or_misrouted_continuation(self):
        bot, sid, task, origin, qid, mid = [uid() for _ in range(6)]
        marker = uid()[:12]
        question = dict(id=qid, reply_kind='question', content='验收代号？', role='assistant', status='sent',
                        question_card=dict(activity_id=qid, task_id=task, decision_kind='task-question'))
        receipt = dict(reply_to_card_id=qid, message_id=mid, session_id=sid, status='done')
        for fault in ('ok', 'duplicate', 'other'):
            f = Mock()
            f.until.side_effect = lambda fn, label: fn()
            f.send.return_value = dict(message_id=origin)
            f.messages.side_effect = [[question], [question], [
                dict(question, card_status='confirmed'), dict(role='user', id=mid, quote=dict(message_id=qid), content=marker),
                dict(role='assistant', id=uid(), status='sent', content=marker)]]
            f.api.post.side_effect = [dict(message_id=uid(), message=dict(quote=dict(message_id=origin))),
                                      dict(message_id=mid), dict(message_id=mid), None, None]
            f.cards.return_value = [dict(receipt, session_id=uid())] if fault == 'other' else [receipt] * (2 if fault == 'duplicate' else 1)
            with self.subTest(fault=fault), patch('chat.api.cases.uid', side_effect=[marker, uid(), uid(), uid()]):
                if fault == 'ok':
                    verify.check_replies(f, bot, sid)
                else:
                    with self.assertRaises(Check):
                        verify.check_replies(f, bot, sid)

    def test_setup_gates_chat_and_cleanup(self):
        for status in ('ready', 'failed', 'initializing', 'unknown'):
            api = Mock(host='fixture', timeout=0)
            bot = uid()
            def post(path, body, code):
                if path == '/bots/' + bot + '/sessions':
                    raise Check('stop after setup')
                self.assertEqual((path, code), ('/bots', 201))
                self.assertEqual(set(body), {'name', 'purpose', 'host_node_id', 'idempotency_key'})
                self.assertTrue(body['purpose'])
                self.assertRegex(body['idempotency_key'], r'^[0-9a-f]{32}$')
                return dict(id=bot, name=body['name'], setup_status='initializing')
            api.post.side_effect = post
            api.get.return_value = dict(id=bot, setup_status=status)
            with self.subTest(status=status), patch.dict(os.environ, PAICO_DEV_ALLOW='ask'), \
                    contextlib.redirect_stdout(io.StringIO()), self.assertRaises(Check):
                verify.smoke(api, 'ask')
            api.get.assert_called_once_with('/bots/' + bot)
            self.assertEqual(api.post.call_count, 2 if status == 'ready' else 1)
            api.delete.assert_called_once_with('/bots/' + bot)

    def test_reply_checks_and_cleans_only_own_task(self):
        bot, sid, task = uid(), uid(), uid()
        api, f = Mock(), Mock(tag='fixture', sessions={})
        api.post.side_effect = [dict(id=bot, name=f.tag), dict(id=sid, title=f.tag)]
        own = dict(id=task, bot_id=bot, session_id=sid, status='needs-you', version=2)
        f.tasks.return_value = [own, dict(own, id=uid(), session_id=uid()), dict(own, id=uid(), bot_id=uid())]
        with patch.object(verify, 'Fixture', return_value=f), patch.dict(os.environ, PAICO_DEV_ALLOW='reply'), \
                patch.object(verify, 'check_replies', side_effect=Check('failed')), \
                contextlib.redirect_stdout(io.StringIO()), self.assertRaises(Check):
            verify.smoke(api, 'reply')
        self.assertEqual(api.call.call_count, 1)
        api.call.assert_called_with('PATCH', '/tasks/' + task, {'status': 'canceled', 'expected_version': 2})
        api.delete.assert_called_once_with('/bots/' + bot)

    def test_timeout_is_not_a_delivery_failure(self):
        api = Mock(timeout=0, target=None)
        f = verify.Fixture(api)
        mid = uid()
        api.get.return_value = {'items': [{'id': mid, 'status': 'sent'},
                                         {'id': uid(), 'role': 'assistant', 'status': 'sent',
                                          'reply_to_message_id': uid()}]}
        with self.assertRaises(verify.WaitExpired):
            f.reply('sid', mid)
        api.get.return_value['items'][0]['status'] = 'failed'
        with self.assertRaisesRegex(Check, '消息投递失败'):
            f.reply('sid', mid)

    def test_answer_strict_and_cleanup(self):
        for fault in ('ok', 'wrong', 'duplicate', 'strict', 'cleanup', 'mcp', 'mcp-error'):
            case = 'mcp' if fault.startswith('mcp') else 'ask'
            api, f = Mock(), Mock(tag='fixture', sessions={})
            bot, sid, mid, service = uid(), uid(), uid(), 'mcp_' + uid()
            api.post.side_effect = [dict(id=bot, name=f.tag), dict(id=sid, title=f.tag)]
            api.call.side_effect = [
                                    dict(id=service, name=f.tag, enabled=True, version=3, tools=[dict(name='draw')]),
                                    dict(enabled=False)]
            if fault == 'cleanup':
                api.delete.side_effect = [Check('failed'), None]
            f.send.return_value = {'message_id': mid}
            f.messages.return_value = [{'reply_to_message_id': mid}] * (2 if fault == 'duplicate' else 1)
            code = uid()
            f.reply.return_value = dict(reply_to_message_id=mid, content=(uid() if fault == 'wrong' else
                                        code if case == 'mcp' else code[:12]))
            if fault == 'mcp-error':
                f.reply.side_effect = Check('no reply')
            f.verify_execution.side_effect = Blocked('no observer')
            draw = dict(url=self.base + '/mcp', key=uid(), batch=uid(), expires_at=float('inf'))
            out = io.StringIO()
            with self.subTest(fault=fault), patch.object(verify, 'Fixture', return_value=f), \
                    patch.object(verify, 'uid', return_value=code), patch.object(verify, 'window', return_value=draw), \
                    patch.dict(os.environ, PAICO_DEV_ALLOW=case, PAICO_DEV_VERIFY_EXECUTION=str(int(fault == 'strict'))), \
                    contextlib.redirect_stdout(out):
                if fault == 'ok':
                    verify.smoke(api, case)
                else:
                    with self.assertRaises(Blocked if fault in ('strict', 'mcp') else Check):
                        verify.smoke(api, case)
                self.assertEqual(f.send.call_count, 1)
                self.assertEqual(f.verify_execution.call_count, int(fault == 'strict'))
                self.assertNotIn(code, out.getvalue())
                self.assertNotIn(draw['key'], out.getvalue())
                expected = [call('/bots/' + bot)]
                if case == 'mcp':
                    path = '/mcp-servers/' + service
                    api.call.assert_called_with('PATCH', path, {'enabled': False, 'expected_version': 3})
                    expected.insert(0, call(path))
                self.assertEqual(api.delete.call_args_list, expected)
