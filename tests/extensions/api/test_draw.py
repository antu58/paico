"""Independent loopback protocol and receipt checks, no product connection."""
import hashlib
import io
import json
import os
import secrets
import tempfile
import threading
import unittest
from http.client import HTTPConnection
from pathlib import Path
from unittest.mock import Mock, patch

from shared.api_common import Check, uid
from extensions.api import mcp_cases as cases

from fixtures.mcp.draw import serve


class Draw(unittest.TestCase):
    def setUp(self):
        self.ledger, self.key = io.StringIO(), secrets.token_hex(24)
        self.server = serve(self.key, self.ledger)
        thread = threading.Thread(target=self.server.serve_forever, args=(0.01,))
        thread.start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(thread.join)
        self.addCleanup(self.server.shutdown)
        self.args = {'name': 'draw', 'arguments': {'batch': secrets.token_hex(16)}}

    def rpc(self, method, params, status=200, key=None):
        client = HTTPConnection(*self.server.server_address, timeout=3)
        self.addCleanup(client.close)
        message = {'method': method, 'params': params, 'jsonrpc': '2.0'}
        if status != 202:
            message['id'] = 42
        client.request('POST', '/mcp', json.dumps(message), {
            'Authorization': 'Bearer ' + (key or self.key), 'Content-Type': 'application/json',
            'MCP-Protocol-Version': '2025-03-26', 'Accept': 'application/json, text/event-stream'})
        response = client.getresponse()
        self.assertEqual(response.status, status)
        if status == 200:
            reply = json.load(response)
            self.assertEqual((reply['id'], reply['jsonrpc']), (42, '2.0'))
            return reply['result']

    def test_short_window(self):
        self.server.batch = self.args['arguments']['batch']
        self.rpc('tools/call', dict(self.args, arguments={'batch': uid()}), 403)
        self.rpc('tools/call', self.args)
        self.rpc('tools/call', self.args, 403)
        self.server.expires = 1
        self.rpc('tools/list', {}, 403)
        self.assertEqual(len(self.ledger.getvalue().splitlines()), 1)
        with self.assertRaises(ValueError):
            serve(self.key, self.ledger, batch=self.server.batch, expires=1)

    def test_list_then_draw_twice(self):
        init = self.rpc('initialize', {'protocolVersion': '2025-03-26'})
        self.assertEqual(init['protocolVersion'], '2025-03-26')
        self.rpc('notifications/initialized', {}, 202)
        tools = self.rpc('tools/list', {})['tools']
        self.assertEqual([t['name'] for t in tools], ['draw'])
        self.assertEqual(tools[0]['inputSchema']['required'], ['batch'])
        self.assertFalse(self.ledger.getvalue())
        codes = [self.rpc('tools/call', self.args)['content'][0]['text'] for _ in range(2)]
        self.assertTrue(len(set(codes)) == 2 and all(len(c) == 32 for c in codes))
        self.assertEqual([json.loads(line) for line in self.ledger.getvalue().splitlines()],
                         [dict(self.args['arguments'], sha256=hashlib.sha256(c.encode()).hexdigest()) for c in codes])

    def test_witness_rejects_wrong_code_extra_calls_and_unattempted_denials(self):
        for fault in ('', 'wrong', 'extra', 'silent'):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory(dir=os.getenv('RUN_DIR')) as tmp:
                ledger = Path(tmp).resolve() / 'draw.jsonl'
                ledger.touch()
                row = {'id': 'mcp_' + uid(), 'enabled': True, 'version': 1, 'tools': [{'name': 'draw'}]}
                disabled = dict(row, enabled=False)
                f = Mock(tag='draw')
                f.api.call.side_effect = [row, disabled, None]
                f.api.get.side_effect = [[row], [disabled], []]
                f.pair.return_value = ('bot', 'sid')
                f.send.return_value = {'message_id': uid()}
                f.reply.return_value = {'content': '不可用'}
                f.evidence.return_value = [[]] if fault == 'silent' else [[['mcp.' + row['id'] + '.draw', 404]]]

                def chat(sid, prompt):
                    self.args['arguments']['batch'] = batch
                    self.assertIn(batch, prompt)
                    self.ledger.seek(0)
                    self.ledger.truncate()
                    code = self.rpc('tools/call', self.args)['content'][0]['text']
                    ledger.write_text(self.ledger.getvalue() * (2 if fault == 'extra' else 1))
                    return uid() if fault == 'wrong' else code

                batch = uid()
                f.chat.side_effect = chat
                with patch.object(cases, 'RUNS', ledger.parent.parent), patch.object(cases, 'uid', return_value=batch), \
                        patch.dict(os.environ, PAICO_DRAW_URL='https://fixture.example/mcp', PAICO_DRAW_KEY=self.key,
                                   PAICO_DRAW_LEDGER=str(ledger), PAICO_E2E_EVIDENCE_FILE='observer'):
                    if fault:
                        with self.assertRaises(Check):
                            cases.draw(f)
                    else:
                        cases.draw(f)
                        self.assertEqual(f.evidence.call_count, 2)
                    f.defer.assert_called_once()

    def test_rejects_before_audit(self):
        for method in ('initialize', 'tools/list', 'tools/call'):
            self.rpc(method, self.args, 401, secrets.token_hex(24))
        self.rpc('tools/call', dict(self.args, name='other'), 400)
        self.rpc('tools/call', dict(self.args, arguments={'batch': 'malformed'}), 400)
        self.assertFalse(self.ledger.getvalue())
