"""No external config, services or model calls."""
import contextlib
import io
import json
import os
import unittest
from unittest.mock import Mock, call, patch

from api.chat import verify
from api.common import Blocked, Check, uid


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
        for case in ('ask', 'memory', 'skill', 'web', 'mcp'):
            with self.assertRaises(Blocked):
                verify.smoke(api, case)
        with patch.dict(os.environ, PAICO_DEV_ALLOW='mcp'), self.assertRaises(Blocked):
            verify.smoke(api, 'mcp')
        self.assertFalse(api.mock_calls)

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
            api.call.side_effect = [dict(name=f.tag, chat=api.target),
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
                expected = [call('/sessions/' + sid), call('/bots/' + bot)]
                if case == 'mcp':
                    path = '/mcp-servers/' + service
                    api.call.assert_called_with('PATCH', path, {'enabled': False, 'expected_version': 3})
                    expected.insert(0, call(path))
                self.assertEqual(api.delete.call_args_list, expected)
