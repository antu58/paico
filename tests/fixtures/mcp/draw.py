"""Loopback-only MCP witness. One process, one private receipt ledger per run."""
import hashlib
import json
import os
import re
import secrets
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

VERSION = '2025-03-26'
BATCH = r'^[0-9a-f]{32}$'
TOOL = {'name': 'draw', 'description': 'Return a new random code for this batch.',
        'inputSchema': {'type': 'object', 'required': ['batch'], 'additionalProperties': False,
                        'properties': {'batch': {'type': 'string', 'pattern': BATCH}}}}


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        if self.path != '/mcp':
            return self.send_error(404)
        if not secrets.compare_digest(self.headers.get('Authorization', '').encode(), self.server.auth):
            return self.send_error(401)
        if time.time() >= self.server.expires:
            return self.send_error(403)
        try:
            length = int(self.headers.get('Content-Length', '0'))
            if not 0 < length <= 16384:
                raise ValueError
            msg = json.loads(self.rfile.read(length))
            method, params = msg['method'], msg.get('params', {})
            if msg['jsonrpc'] != '2.0' or not isinstance(params, dict):
                raise ValueError
            if method == 'notifications/initialized' and 'id' not in msg:
                self.send_response(202)
                return self.end_headers()
            if type(msg['id']) is not int:
                raise ValueError
            if method == 'initialize' and params['protocolVersion'] == VERSION:
                result = {'protocolVersion': VERSION, 'capabilities': {'tools': {}},
                          'serverInfo': {'name': 'draw-fixture', 'version': '1'}}
            elif method == 'tools/list':
                result = {'tools': [TOOL]}
            elif method == 'tools/call' and params['name'] == 'draw':
                args = params['arguments']
                if set(args) != {'batch'} or not re.fullmatch(BATCH, args['batch']):
                    raise ValueError
                if time.time() >= self.server.expires or self.server.batch and (
                        self.server.batch != args['batch'] or self.server.called):
                    return self.send_error(403)
                self.server.called = True
                code = secrets.token_hex(16)
                receipt = {'batch': args['batch'], 'sha256': hashlib.sha256(code.encode()).hexdigest()}
                self.server.ledger.write(json.dumps(receipt) + '\n')
                self.server.ledger.flush()
                result = {'content': [{'type': 'text', 'text': code}]}
            else:
                raise ValueError
        except (ValueError, KeyError, TypeError):
            return self.send_error(400)
        body = json.dumps({'jsonrpc': '2.0', 'id': msg['id'], 'result': result}).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def serve(key, ledger, *, batch=None, expires=None):
    if batch is not None or expires is not None:
        if not re.fullmatch(BATCH, batch or '') or not time.time() < (expires or 0) <= time.time() + 600:
            raise ValueError('Expected one batch and a deadline within ten minutes')
    if len(key) < 32 or not key.isascii() or not key.isalnum():
        raise ValueError('Provide a disposable alphanumeric fixture key (32+ characters)')
    server = HTTPServer(('127.0.0.1', 0), Handler)
    server.batch, server.expires, server.called = batch, expires or float('inf'), False
    server.auth, server.ledger = ('Bearer ' + key).encode(), ledger
    return server


if __name__ == '__main__':
    out = Path(os.environ['RUN_DIR']).resolve()
    if Path(__file__).resolve().parents[2] / '.runs' not in out.parents:
        raise SystemExit('Use the current isolated RUN_DIR')
    with (out / 'draw.jsonl').open('x') as ledger, serve(
            os.environ.pop('PAICO_DRAW_KEY', ''), ledger, batch=os.getenv('PAICO_DRAW_BATCH'),
            expires=int(os.getenv('PAICO_DRAW_EXPIRES', '0')) or None) as server:
        print(f'http://127.0.0.1:{server.server_port}/mcp', flush=True)
        server.serve_forever()
