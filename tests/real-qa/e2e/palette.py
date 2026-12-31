"""Single read-only MCP tool. Bind loopback only; TLS terminates at an approved test endpoint."""
import json
import os
import secrets
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

from common import append, run_dir
from fixtures.mcp.draw import VERSION

TOOL = dict(name='theme_seed', description='读取小游戏主题配色种子', annotations={'readOnlyHint':True},
            inputSchema=dict(type='object', properties={}, additionalProperties=False))


def server(root, key):
    if len(key) < 32 or not key.isascii() or not key.isalnum():
        raise ValueError('disposable fixture authorization required')

    (root/'palette.jsonl').touch(exist_ok=False)

    class Palette(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_POST(self):
            if self.path != '/mcp':
                return self.send_error(404)
            if not secrets.compare_digest(self.headers.get('Authorization','').encode(), ('Bearer '+key).encode()):
                return self.send_error(401)
            try:
                size = int(self.headers['Content-Length'])
                if not 0 < size <= 16384:
                    raise ValueError
                msg = json.loads(self.rfile.read(size))
                method, params = msg['method'], msg.get('params', {})
                if msg['jsonrpc'] != '2.0' or not isinstance(params, dict):
                    raise ValueError
                if method == 'notifications/initialized' and 'id' not in msg:
                    self.send_response(202)
                    return self.end_headers()
                if type(msg['id']) is not int:
                    raise ValueError
                if method == 'initialize' and params['protocolVersion'] == VERSION:
                    result = dict(protocolVersion=VERSION, capabilities={'tools':{}}, serverInfo=dict(name='palette', version='1'))
                elif method == 'tools/list':
                    result = dict(tools=[TOOL])
                elif method == 'tools/call' and params == dict(name=TOOL['name'], arguments={}):
                    append(root/'palette.jsonl', dict(at=time.time()))
                    result = dict(content=[dict(type='text', text='#487C96')])
                else:
                    raise ValueError
            except (KeyError, TypeError, ValueError):
                return self.send_error(400)
            body = json.dumps(dict(jsonrpc='2.0', id=msg['id'], result=result)).encode()
            self.send_response(200)
            self.send_header('Content-Type','application/json')
            self.send_header('Content-Length', str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    return HTTPServer(('127.0.0.1', 0), Palette)


if __name__ == '__main__':
    with server(run_dir(), os.environ.pop('PAICO_QA_PALETTE_KEY','')) as http:
        print(f'http://127.0.0.1:{http.server_port}/mcp', flush=True)
        http.serve_forever()
