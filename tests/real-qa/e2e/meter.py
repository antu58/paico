"""Loopback-only OpenAI base_url. Ledger amounts are integer micro-USD."""
import argparse
import http.client
import json
import math
import re
import threading
import time
from decimal import Decimal
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlsplit

from common import append, read, run_dir


def segments(request):
    # host.mjs render(): rules + instruction + memory_rules + LF + context JSON.
    texts = [request.get('instructions'), request.get('input')]
    for m in request.get('messages', []) + (request['input'] if isinstance(request.get('input'), list) else []):
        if isinstance(m, dict):
            parts = m.get('content', m.get('text'))
            if isinstance(parts, list):
                texts.extend(p.get('text') for p in parts if isinstance(p, dict))
            else:
                texts.append(parts)
    sizes = {}
    for text in texts:
        if not isinstance(text, str) or 'You are a Pai in PaiCo.' not in text:
            continue
        prefix, _, raw = text.rpartition('\n')
        try:
            ctx = json.loads(raw)
        except ValueError:
            continue
        if not isinstance(ctx, dict) or 'results' not in ctx:
            continue
        for key in ('main', 'soul', 'profile', 'history', 'input', 'resources', 'results'):
            field = 'contracts' if key == 'main' else key
            s = prefix if key == 'main' else ''
            if field in ctx:
                s += json.dumps(ctx[field], ensure_ascii=False, separators=(',', ':'))
            # Same heuristic as runtime/bot-runtime/host-context.mjs; never bill it.
            n = len(s.encode())
            extra = len(re.findall(r'[^a-zA-Z0-9 \x80-\U0010ffff]', s))
            for suffix, count in [('_bytes', n), ('_est', math.ceil((n + extra) / 3))]:
                sizes[key+suffix] = sizes.get(key+suffix, 0) + count
    return sizes


def usage(data):
    try:
        u = data.get('response', data)['usage']
        d = u.get('input_tokens_details') or u.get('prompt_tokens_details') or {}
        counts = dict(i=u.get('input_tokens', u.get('prompt_tokens')), o=u.get('output_tokens', u.get('completion_tokens')))
        c = d.get('cached_tokens', u.get('cached_input_tokens'))
        w = d.get('cache_write_tokens', u.get('cache_creation_input_tokens'))
        if c is not None:
            counts['c'] = c
        if w is not None:
            counts['w'] = w
        if all(type(v) is int and v >= 0 for v in counts.values()) and (c or 0) + (w or 0) <= counts['i']:
            return counts
    except (AttributeError, TypeError, KeyError):
        pass


def resume(total, previous):
    """Only for confirmed cumulative Codex callbacks, never per-request HTTP usage."""
    if previous is None:
        return None
    if any(total[k] < previous[k] for k in ('i', 'o')):
        return total
    diff = {k: max(0, total[k] - previous[k]) for k in total}
    diff['c'] = min(diff['i'], diff['c'])
    diff['w'] = min(diff['i'] - diff['c'], diff['w'])
    return diff


def level(spent, cap):
    return max(n for n in (0, 70, 85, 100) if 100*spent >= n*cap)


def calls(root):
    return read(root / 'proxy-calls.jsonl')


def summary(rows):
    result = {}
    if not rows:
        return result
    # Never report a partial sum as the full total.
    fields = set.intersection(*(set(r) for r in rows))
    for unit in ('call', 'turn', 'task'):
        if unit != 'call' and unit not in fields:
            continue
        result[unit] = {}
        for field in fields & {'i', 'o', 'c', 'w', 'micro', 'main_est', 'main_bytes'}:
            groups = {}
            for index, row in enumerate(rows):
                key = index if unit == 'call' else (row.get('task'), row[unit])
                groups[key] = groups.get(key, 0) + row[field]
            values = sorted(groups.values())
            n = len(values)
            result[unit][field] = [sum(values)/n, values[math.ceil(.95*n)-1], values[-1], sum(values)]
    return result


def server(root, upstream, model, rates, cap, reserve, seconds, port):
    u = urlsplit(upstream)
    if (not all(math.isfinite(rate) for rate in rates) or not u.hostname or u.username is not None or u.query or u.fragment or
            not (u.scheme == 'https' or u.scheme == 'http' and u.hostname == '127.0.0.1') or
            not 0 < reserve <= cap or seconds <= 0 or min(rates) < 0 or max(rates) <= 0):
        raise ValueError('invalid upstream or limits')
    root.mkdir(exist_ok=True)
    ledger = root / 'proxy-calls.jsonl'
    ledger.touch(exist_ok=False)  # no parallel ledger owners or budget reset on restart
    lock = threading.Lock()
    spent = held = 0
    deadline = time.monotonic() + seconds
    stop = root / 'STOP'

    class Relay(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_POST(self):
            nonlocal spent, held
            path = self.path.removeprefix('/v1')
            if path.split('?', 1)[0] not in ('/responses', '/chat/completions'):
                return self.send_error(404)
            try:
                size = int(self.headers.get('Content-Length', 0))
                if not 0 < size <= 64*1024*1024:
                    return self.send_error(411)
                body = self.rfile.read(size)
                req = json.loads(body)
                if req['model'] != model:
                    return self.send_error(403)
                row = dict(at=time.time(), task=int(self.headers.get('X-QA-Task', 1)), **segments(req))
                if 'X-QA-Turn' in self.headers:
                    row['turn'] = int(self.headers['X-QA-Turn'])
            except (KeyError, ValueError, TypeError, AttributeError):
                return self.send_error(400)
            with lock:
                if time.monotonic() >= deadline:
                    stop.touch()
                if (stop.exists() or spent + held + reserve > cap
                        or level(spent, cap) >= 85 and self.headers.get('X-QA-Expand') == '1'):
                    return self.send_error(429)
                held += reserve
            conn = None
            counts = None
            try:
                cls = http.client.HTTPSConnection if u.scheme == 'https' else http.client.HTTPConnection
                conn = cls(u.hostname, u.port, timeout=min(120, seconds))
                headers = {k: v for k, v in self.headers.items() if k.lower() not in
                           ('host', 'connection', 'accept-encoding', 'transfer-encoding') and not k.lower().startswith('x-qa-')}
                conn.request('POST', u.path.rstrip('/') + path, body, headers)
                response = conn.getresponse()
                row['status'] = response.status
                self.send_response(response.status)
                for k, v in response.getheaders():
                    if k.lower() not in ('transfer-encoding', 'connection', 'server', 'date'):
                        self.send_header(k, v)
                self.end_headers()
                stream = response.headers.get_content_type() == 'text/event-stream'
                for raw in (response if stream else [response.read()]):
                    if not stream or raw.startswith(b'data:'):
                        try:
                            counts = usage(json.loads(raw[5:] if stream else raw)) or counts
                        except ValueError:
                            pass
                    self.wfile.write(raw)
            except (OSError, http.client.HTTPException):
                if 'status' not in row:
                    self.send_error(502)
                row['broken'] = 1
            finally:
                if conn:
                    conn.close()
                with lock:
                    held -= reserve
                    if counts:
                        row.update(counts)
                        # Missing cache details are not zero. Price only when the split cannot change the bill.
                        if ('c' in row or rates[0] == rates[1]) and ('w' in row or rates[0] == rates[2]):
                            c, w = row.get('c', 0), row.get('w', 0)
                            tokens = [row['i'] - c - w, c, w, row['o']]
                            row['micro'] = math.ceil(sum(a*b for a, b in zip(tokens, rates)))
                            spent += row['micro']
                    if 'micro' not in row or row['micro'] > reserve or spent >= cap:
                        stop.touch()
                    row.update(level=level(spent, cap), end=time.time())
                    if row['level'] or stop.exists():
                        print('budget', row['level'], 'stop', int(stop.exists()), flush=True)
                    try:
                        append(ledger, row)
                    except OSError:
                        spent = cap
                        raise

    return ThreadingHTTPServer(('127.0.0.1', port), Relay)


if __name__ == '__main__':
    p = argparse.ArgumentParser(prog='qa-metering-proxy')
    p.add_argument('--approved', action='store_true', required=True)
    p.add_argument('upstream')
    p.add_argument('model')
    p.add_argument('--rates', nargs=4, type=Decimal, required=True)
    p.add_argument('--cap', type=int, default=3000000)
    p.add_argument('--reserve', type=int, required=True)
    p.add_argument('--seconds', type=int, default=900)
    p.add_argument('--port', type=int, default=8119)
    a = p.parse_args()
    if a.cap > 12000000 or a.seconds > 3600:
        p.error('单轮最高 12 美元 / 60 分钟')
    with server(run_dir(), a.upstream, a.model, a.rates, a.cap, a.reserve, a.seconds, a.port) as relay:
        relay.serve_forever()
