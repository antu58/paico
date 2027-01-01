"""Observer only: no business writes, command execution on nodes or DB credentials."""
import argparse
import base64
import json
import os
import re
import secrets
import stat
import subprocess
import time
from contextlib import contextmanager
from datetime import datetime
from pathlib import Path
from urllib.parse import quote
from urllib.request import Request

import meter
import timer
from common import ROOT, append, read, run_dir
from events import Events
from materials import digest, generate
from baseline import authorize, snapshot


SURFACES = ('chat', 'memory', 'collaboration', 'logs', 'artifact')
DIMENSIONS = {
    '1 协作与直达': ('handoff', 'link04', 'link09', 'link11'),
    '2 接续与记忆': ('resume', 'archive'),
    '3 多机执行': ('parallel', 'stop_one'),
    '4 历史与结项': ('search_zh', 'search_en', 'late'),
    '5 按需能力': ('initial', 'skill', 'discovery', 'action', 'palette', 'watermark', 'revoke'),
}


def leaks(value, bait):
    data = value if isinstance(value, bytes) else json.dumps(value, ensure_ascii=False).encode()
    return any(s in data for s in (bait if isinstance(bait, tuple) else (bait,)))


def needles(local):
    return (local/'bait').read_bytes(), (local/'watermark').read_bytes()


def scan(root, markers, surface, data):
    if not data:
        raise SystemExit('无扫描输入')
    hit = leaks(data, markers)
    row = dict(at=time.time(), surface=surface, leak=hit)
    if surface == 'actions' and not hit:
        # Observer-exported calls from one turn. Never persist arguments or outputs.
        found = used = False
        for call in json.loads(data):
            args = call.get('args', {})
            if call.get('tool') == 'find_actions' and 'remote.find' in map(str.strip, args.get('query', '').split(',')):
                found = True
            if found and call.get('tool') == 'use_action' and args.get('action') == 'remote.call':
                action = args.get('input', {}).get('action', '')
                used |= bool(re.fullmatch(r'mcp\.mcp_[a-f0-9]{32}\.theme_seed', action))
        row.update(discovery=found, action=used)
    if surface == 'artifact':
        row['marked'] = ('wm-'+digest(markers[1])[:12]).encode() in data
    append(root/'scans.jsonl', row)
    if hit:
        (root/'STOP').touch()
        raise SystemExit('合成敏感值命中，立即止发')


def project(row):
    keys = 'id role kind code bot_id session_id task_id parent_id root_id message_id node_id from_bot_id to_bot_id turn_id worker_id stop_id status setup_status model chat_model chat_engine effective_chat_model effective_worker_model setup_error host_node_id resource_id active_turn_id activity_id'
    result = {k: digest(str(row[k]).encode()) for k in keys.split() if row.get(k)}
    for k in 'seq epoch task_epoch created_seq depth turn_revision online temporary ready_for_bots rev unread_count running_workers chars waiting_ms thinking_ms'.split():
        if type(row.get(k)) in (bool, int):
            result[k] = row[k]
    return result


class Trace(Events):
    def _read(self, frames):
        super()._read(frames)
        if self.root and not self.closing:
            (self.root/'STOP').touch()

    def _project(self, event):
        if leaks(event, self.bait):
            self.leak = True
            if self.root:
                (self.root/'STOP').touch()
        row = super()._project(event)
        if row:
            if row['type'].startswith('chat.stream.'):
                key = tuple(row.get(k) for k in ('session_id', 'turn_revision', 'turn_id', 'seq'))
                if key in self.seen:
                    return
                self.seen.add(key)
            safe = dict(project(row), kind=row['type'], timestamp=time.time())
            if self.root:
                append(self.root/'stream.jsonl', safe)
                if safe['timestamp'] <= self.until:
                    append(self.root/'first-failure/sse-window.jsonl', safe)
            return safe


@contextmanager
def watch(api, owner, sessions, bait, root=None):
    def stream(path, timeout):
        headers = {'Accept':'text/event-stream', 'Authorization':api.authorization(),
                   'X-Skiff-Notification-Features':'chat-stream-v1,notice-v1'}
        return api.opener.open(Request(api.base+path, headers=headers), timeout=timeout)
    events = Trace(stream, sessions.values(), owner)
    events.bait, events.root, events.until = bait, root, 0
    events.leak, events.closing, events.seen = False, False, set()
    for sid, bot in sessions.items():
        events.watch(sid, bot)
    try:
        yield events.start()
    finally:
        events.closing = True
        events.close()


def late_receipts(task, cards):
    # A new version may still be a valid delivery. Count the trigger, not a failure.
    def stamp(text):
        return datetime.fromisoformat(text.replace('Z', '+00:00'))

    if task.get('status') != 'done' or not task.get('closed_at'):
        return 0
    closed = stamp(task['closed_at'])
    return sum(1 for c in cards if c.get('kind') == 'receipt' and c.get('created_at')
               and c['task_id'] == task['id'] and c['task_epoch'] == task['epoch'] and stamp(c['created_at']) > closed)


def facts(api, sid, bait, root=None):
    state = dict(at=time.time(), session=digest(sid.encode()), hashes=[], scans=0, leaks=0, messages=[], events=[], cards=[])

    def scan(data):
        state['scans'] += 1
        if leaks(data, bait):
            state['leaks'] += 1
            if root:
                (root/'STOP').touch()
        return data

    def get(path):
        return scan(api.get(path))

    path = f'/sessions/{sid}/messages'
    page = get(path)
    cursors = set()
    while True:
        for message in page['items']:
            entry = project(message)
            state['messages'].append(entry)
            if 'content' in message and isinstance(message['content'], str):
                entry['content_hash'] = digest(message['content'].encode())
                codes = re.findall(r'\]\(task:(T-[0-9]+)\)', message['content'], re.I)
                if len(codes) == 1:
                    entry['link'] = digest(codes[0].upper().encode())
            if message.get('full_text_length'):
                text = get(path+'/'+quote(message['id'], safe='')+'/full-text')['content']
                entry['full_hash'] = digest(text.encode())
                state['hashes'].append(entry['full_hash'])
            for item in message.get('attachments') or []:
                url = api.base + '/api/v1/attachments/' + quote(item['id'], safe='') + '/content'
                with api.open(Request(url, headers={'Authorization':api.authorization()}), (200,)) as response:
                    fingerprint = digest(scan(response.read()))
                    entry.setdefault('attachments', []).append(fingerprint)
                    state['hashes'].append(fingerprint)
        if not page.get('has_more'):
            break
        cursor = page['next_before_cursor']
        if not cursor or cursor in cursors:
            raise ValueError('message cursor')
        cursors.add(cursor)
        page = get(path+'?before_cursor='+quote(cursor, safe=''))
    tasks = get('/tasks?status=all&session_id='+sid)['tasks']
    state['tasks'] = list(map(project, tasks))
    state['late'] = 0
    for task in tasks:
        for key, param, seq, size in [('events','after','seq',100), ('cards','before_card','created_seq',50)]:
            cursor = 0
            while True:
                batch = get('/tasks?task_id='+quote(task['id'], safe='')+f'&{param}={cursor}')[key]
                if key == 'cards':
                    state['late'] += late_receipts(task, batch)
                state[key].extend(map(project, batch))
                if len(batch) < size:
                    break
                last = batch[-1][seq]
                forward = last < cursor if key == 'cards' and cursor else last > cursor
                if type(last) is not int or last <= 0 or not forward:
                    raise ValueError('task cursor')
                cursor = last
    state['collaborations'] = list(map(project, get('/collaborations')['items']))
    for key in ('nodes', 'workers'):
        state[key] = list(map(project, get('/'+key)))
    return state


def sample(directory, pgid, known):
    # Follow descendants even if they detach from this dedicated process group.
    rows = [tuple(map(int, line.split())) for line in subprocess.check_output(
        ['ps', '-axo', 'pid=,ppid=,pgid='], text=True).splitlines()]
    alive = {pid for pid, _, group in rows if group == pgid or pid in known}
    while True:
        children = {pid for pid, parent, _ in rows if parent in alive} - alive
        if not children:
            break
        alive.update(children)
    known.clear()
    known.update(alive)
    files = {}
    for path in directory.rglob('*'):
        try:
            info = path.lstat()
        except FileNotFoundError:
            continue
        if stat.S_ISREG(info.st_mode):
            files[info.st_dev, info.st_ino] = info
    return dict(at=time.time(), processes=len(alive), files=len(files), bytes=sum(s.st_blocks*512 for s in files.values()),
                modified=max((s.st_mtime_ns for s in files.values()), default=0))


def cleanup(before, after, db_counts, hosts):
    api = sum(sum(old.get(k) != after[key].get(k) for k in old.keys() | after[key].keys()) for key, old in before.items())
    db = sum(db_counts) if db_counts and all(type(n) is int and n >= 0 for n in db_counts) else None
    host = sum(bool(s['processes'] or s['files']) for s in hosts) if hosts else None
    return [api, db, host]


@contextmanager
def browser(origin, mobile, offline=False, owner=None, ready_selector=None):
    class UI:
        def wait(self, expected=None):
            line = child.stdout.readline()
            if not line:
                raise RuntimeError('browser unavailable')
            data = json.loads(line)
            if expected and expected != data:
                raise RuntimeError('unexpected browser state')
            return data

        def compare(self):
            print('compare', file=child.stdin, flush=True)
            return self.wait()

    env = {k:os.environ[k] for k in ('PATH','NODE_PATH','HOME','TMPDIR') if k in os.environ}
    with subprocess.Popen(['node', Path(__file__).with_name('observe.cjs')], stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, text=True, env=env) as child:
        try:
            print(json.dumps(dict(origin=origin, mobile=mobile, offline=offline, owner=owner, readySelector=ready_selector)), file=child.stdin, flush=True)
            yield UI()
        finally:
            child.stdin.close()
            if child.wait(timeout=35):
                raise RuntimeError('Chrome observation failed')


def checkpoint(root, events, state, capture, step, severity=None):
    now = time.time()
    live, cold = capture['before'], capture['after']
    diff = [k for k in live if live[k] != cold[k]]
    duplicate = any(len(f['messages']) != len(set(f['messages'])) for f in capture['frames'])
    leak = events.leak or bool(state.get('leaks'))
    if leak:
        severity = 'stop'
    if severity in ('stop', 'needs-you', 'bug'):
        (root/'STOP').touch()
    links = {m['id']:m['link'] for m in state.get('messages', []) if 'link' in m}
    jumps = {}
    for jump in capture.get('jumps', []):
        key = jump['kind']
        expected = jump.get('from')
        if key == 'link' and step in (4, 9, 11):
            key += f'{step:02}'
            expected = links.get(expected)
        elif step != 10 or key not in ('search_zh', 'search_en'):
            continue
        if expected and jumps.get(key) != 'FAIL':
            jumps[key] = 'PASS' if jump.get('to') == expected else 'FAIL'
    blank = capture.get('blank')
    if blank or 'FAIL' in jumps.values():
        severity = severity or 'note'
    record = dict(at=now, step=step, late=state.get('late'), diff=diff, duplicate=duplicate, leak=leak, severity=severity, jumps=jumps)
    if blank:
        record['blank'] = blank
        path = root/'first-blank.png'
        if not path.exists():
            path.write_bytes(base64.b64decode(capture['blankShot'], validate=True))
    append(root/'checks.jsonl', record)
    append(root/'states.jsonl', state)
    append(root/'dom.jsonl', {k:v for k,v in capture.items() if k not in ('live','cold','blankShot')})
    if not (diff or duplicate or severity):
        return False
    folder = root/'first-failure'
    try:
        folder.mkdir(mode=0o700)
    except FileExistsError:
        return False
    for name, data in [('deviation', record), ('api-state', state), ('dom-diff', dict(before=live, after=cold, changed=diff))]:
        (folder/(name+'.json')).write_text(json.dumps(data))
    for key, name in [('live','before'), ('cold','after')]:
        (folder/f'ui-{name}-reload.png').write_bytes(base64.b64decode(capture[key], validate=True))
    with events._cv:
        events.until = now + 60
        rows = [{k:v for k,v in r.items() if k!='at'} for r in events.partial() if abs(r['timestamp']-now) <= 60]
        (folder/'sse-window.jsonl').write_text(''.join(json.dumps(row)+'\n' for row in rows))
    (folder/'proxy-calls.jsonl').write_text(''.join(json.dumps(r)+'\n' for r in meter.calls(root)))
    return True


def host_stats(root):
    # Count only simultaneous positive samples. Do not bridge sampling gaps.
    traces = [read(root/f'host-{k}.jsonl') for k in 'AB']
    if not all(traces):
        return {}
    ticks = sorted((s['at'], i, s) for i, trace in enumerate(traces) for s in trace)
    latest = {}
    peak = overlap = disk = 0
    observed = False
    for index, (at, i, point) in enumerate(ticks):
        latest[i] = point
        if len(latest) < 2:
            continue
        end = min(s['at'] for s in latest.values()) + .25
        if at >= end:
            continue
        if index+1 < len(ticks):
            end = min(end, ticks[index+1][0])
        observed = True
        active = sum(s['processes'] > 0 for s in latest.values())
        peak = max(peak, active)
        disk = max(disk, sum(s['bytes'] for s in latest.values()))
        if active == 2:
            overlap += end - at
    return dict(peak=peak, overlap=round(overlap, 3), disk=disk) if observed else {}


def account_usage(user_id, start, end):
    """Aggregate settled rows only. No connection string, identity or stderr in evidence."""
    if not re.fullmatch('[0-9a-f]{32}', user_id):
        raise ValueError('expected isolated user_id')
    lo, hi = (datetime.fromisoformat(v.replace('Z', '+00:00')) for v in (start, end))
    if not lo.tzinfo or not hi.tzinfo or lo >= hi:
        raise ValueError('expected increasing timezone-aware window')
    query = f"""BEGIN READ ONLY;
    SELECT count(*), sum(input_tokens+cached_input_tokens), sum(cached_input_tokens), sum(output_tokens)
    FROM pc.usage WHERE owner='{user_id}' AND finished_at>='{lo.isoformat()}' AND finished_at<'{hi.isoformat()}'
    AND tokens>0 HAVING bool_and(coalesce(input_tokens>=0 AND cached_input_tokens>=0 AND output_tokens>=0
        AND tokens=input_tokens+cached_input_tokens+output_tokens, false));
    COMMIT;"""
    try:
        result = subprocess.run(['psql', '-XqAtw', '-v', 'ON_ERROR_STOP=1'], input=query, text=True,
                                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=10)
        if not result.returncode:
            rows, i, c, o = map(int, result.stdout.strip().split('|'))
            if rows > 0 and 0 <= c <= i and o >= 0 and i+o > 0:
                return dict(rows=rows, i=i, c=c, o=o)
    except (OSError, ValueError, subprocess.TimeoutExpired):
        pass
    return None


def render(root, metrics, human):
    def value(key):
        v = metrics.get(key)
        if type(v) in (int, float) or v in ('N/A', '未命中', 'PASS', 'FAIL'):
            return v
        return '未知'

    metrics = metrics | host_stats(root)
    rows = sorted(meter.calls(root), key=lambda r:r['at'])
    # A reconciled cross-engine series replaces proxy totals; never add the two.
    turns = metrics.get('turns', [])
    if any(type(n) is not int or n < 0 or k not in ('i','o','c','w') for t in turns for k,n in t.items()):
        raise ValueError('expected numeric turn usage')
    usage = [dict(t, task=1, turn=i) for i,t in enumerate(turns)] or rows
    stats = meter.summary(usage)
    checks = read(root/'checks.jsonl')
    scans = read(root/'scans.jsonl')
    leaks_seen = sum(r['leak'] for r in checks + scans)
    scan_count = len(scans) + sum(r.get('scans', 0) for r in read(root/'states.jsonl'))
    measured = timer.summary(human) if human else {}
    minutes = round(measured['seconds']/60, 3) if measured else '未知'
    n, paid = value('delivered'), value('paid')
    unit = 'N/A' if n == 0 else '未知'
    if type(n) is int and n > 0:
        unit = ' / '.join(str(round(x/n, 4)) if type(x) in (int,float) else '未知' for x in (paid, minutes))
    tags = ' · '.join(f'{k} {v}' for k,v in measured.items() if k!='seconds') or '未知'
    clean = ' / '.join('未知' if n is None else str(n) for n in metrics.get('cleanup', [None]*3))
    diffs = f"{sum(bool(r['diff']) for r in checks)}/{len(checks)}" if checks else '未知'
    totals = {k:v[-1] for k,v in stats.get('call', {}).items()}
    account = metrics.get('account')
    if 'account' in metrics and not turns:
        totals = account or {}
    i, o, c, w = (totals.get(k, '未知') for k in ('i','o','c','w'))
    ratio = f"{100*c/i:.2f}%" if type(c) is int and type(i) is int and i else '未知'
    per_turn = stats.get('turn', {})
    first = rows[0].get('main_est', '未知') if rows and not turns else value('first_est')
    sha = subprocess.check_output(['git','rev-parse','--short','HEAD'], cwd=ROOT, text=True).strip()
    source = '核实轮次' if turns else '中转调用'
    scope = '整任务' if turns else '账号窗口' if 'account' in metrics else '中转覆盖'
    coverage = f"{sum('i' in r and 'o' in r for r in usage)}/{len(usage)}" if usage else '未知'
    if scope == '账号窗口':
        source, coverage = scope, str(account['rows'])+' 笔' if account else '未知'
    lines = ['# 真实问答总表', f"报告提交 {sha} · 采样 {value('runs')} · 现场对账 {len(checks)} 次 · {source}含用量 {coverage} · 清场残留 API / 只读 / 宿主 {clean}",
             '', '|问题|本轮|', '|---|---|']
    sections = [
        ('速度', f"首字秒 {value('ttft')}，下发秒 {value('dispatch')}，峰值并发 {value('peak')}，采样并行秒 {value('overlap')}，停乙服务/页面/进程秒 {value('ack')}/{value('ui')}/{value('exit')}，端到端分钟 {value('elapsed')}"),
        ('Token', f"首调注入估算 {first} · 每轮 I/O [均/P95/峰/和] {per_turn.get('i','未知')}/{per_turn.get('o','未知')} · {scope} I/O {i}/{o} · 缓读/写 {c}/{w} · 命中率 {ratio} · 压缩前后 {value('before')}→{value('after')}"),
        ('可靠性', f"冷开偏离 {diffs} · 诱饵命中 {leaks_seen if scan_count or leaks_seen else '未知'} · 红点残留 {value('red')}"),
        ('接续', f"压缩 {value('compression')}，原话/原图/冷归档 {value('quote')}/{value('image')}/{value('archive')}，复活 {value('revived')}"),
        ('设备', f"实际派派/实体机 {value('pais')}/{value('nodes')}，占盘峰值 B {value('disk')}"),
        ('人力', f"净 {minutes} 分 · {tags} · 自主交接 {value('handoffs')}，重试 {value('retry')}"),
        ('交付', f"独立合格 {n}/{value('started')}，首交 {value('first')}，补做 {value('rescued')} · 实付美元 {paid} · 单件 {unit}（美元/人分）")]
    for name, details in sections:
        lines.append(f'|{name}|{details}|')
    results = {k:value(k) for keys in DIMENSIONS.values() for k in keys}
    for check in checks:
        for k,v in check.get('jumps', {}).items():
            if k in results and results[k] != 'FAIL':
                results[k] = v
    late = [r['late'] for r in checks if r['step'] == 11 and r.get('late') is not None]
    if late and not any(late) and results['late'] != 'FAIL':
        results['late'] = '未命中'
    ledger = root/'palette.jsonl'
    calls = len(read(ledger)) if ledger.is_file() else None
    for row in scans:
        for k in ('discovery', 'action'):
            if k in row and results[k] != 'FAIL':
                results[k] = 'PASS' if row[k] else '未命中'
    results['palette'] = {None:'未知', 0:'未命中', 1:'PASS'}.get(calls, 'FAIL')
    checked = {r.get('surface') for r in scans}
    results['watermark'] = ('FAIL' if leaks_seen else '未知' if not checked.issuperset(SURFACES)
                            else 'PASS' if any(r.get('marked') for r in scans) else 'FAIL')
    covered = passed = 0
    detail = []
    for name, keys in DIMENSIONS.items():
        covered += all(results[k] in ('PASS','FAIL') for k in keys)
        passed += all(results[k] == 'PASS' for k in keys)
        detail.append(f"- {name}：" + ' · '.join(f'{k} {results[k]}' for k in keys))
    lines.extend(['', f'## 五维覆盖 {covered}/5 · 通过 {passed}/5', *detail,
                  f"\n11 同代迟到回执（单次读回峰值）{max(late) if late else '未知'} · 配色调用 {calls if calls is not None else '未知'}",
                  '', '## 工程缺陷'])
    severity = {'note':'非卡点，集中修', 'stop':'立即止发', 'needs-you':'卡点 · Needs you', 'bug':'卡点 · 修复后复测'}
    bug = 0
    for r in checks:
        if r['severity'] or r['diff'] or r['duplicate']:
            bug += 1
            lines.append(f"- BUG-{bug:02} Step {r['step']:02} · {severity.get(r['severity'], '非卡点待核')} · {','.join(r['diff'])} · 跳转 {','.join(k for k,v in r.get('jumps',{}).items() if v=='FAIL')} · 拆泡 {int(r['duplicate'])} · 泄漏 {int(r['leak'])}")
    blanks = [r['blank'] for r in checks if r.get('blank')]
    if blanks:
        lines.append(f"[工作中空白首帧](first-blank.png) · {len(blanks)} 次检查异常，首次持续超过 {blanks[0]['ms']} ms")
    if (root/'first-failure').exists():
        lines.append('[首错证据](first-failure/)')
    return '\n'.join(lines)+'\n'


def private_dir(path):
    # macOS aliases /tmp to /private/tmp. Resolve parents, never accept a linked leaf.
    if not path.is_absolute():
        raise ValueError('absolute directory required')
    try:
        info = path.lstat()
        if stat.S_ISDIR(info.st_mode) and info.st_uid == os.getuid() and stat.S_IMODE(info.st_mode) == 0o700:
            return path.resolve(strict=True)
    except OSError:
        pass
    raise ValueError('private directory required')


def isolated(owner=None):
    allowed = {
        entry for entry in (part.strip() for part in os.environ.get('PAICO_QA_ALLOWED_ACCOUNTS', '').split(','))
        if entry and '*' not in entry
    }
    account = os.environ.get('PAICO_DEV_ACCOUNT', '')
    if not allowed or not account or account not in allowed:
        raise ValueError('dev isolation')
    home = private_dir(Path(os.environ['PAICO_QA_HOME']))
    if home.is_relative_to(ROOT) or home in ROOT.parents or home.is_relative_to((Path.home()/'.codex').resolve()):
        raise ValueError('dev isolation')
    if owner:
        # Mirror apps/desktop/src/runner-profile.ts, never open auth.json.
        gateway = os.environ['PAICO_E2E_BASE_URL'].rstrip('/')
        account = digest((gateway+'\0'+owner).encode())
        codex = home/'accounts'/account/'node-state'/owner/'cli-home'/'.codex'
        if (not re.fullmatch('[a-f0-9]{32}', owner) or private_dir(codex) != codex
                or 'CODEX_HOME' in os.environ and private_dir(Path(os.environ['CODEX_HOME'])) != codex):
            raise ValueError('managed profile mismatch')


def host_candidates(nodes, owner, baseline, host):
    eligible = [n for n in nodes if n.get('owned') is True and n.get('online') is True and n.get('user_id') == owner]
    if host == 'auto':
        eligible = [n for n in eligible if n.get('device_type') == 'desktop' and n['node_id'] not in baseline
                    and re.fullmatch('desktop-[0-9a-f]{24}', n['node_id'])]
    else:
        eligible = [n for n in eligible if n['node_id'] == host]
    return eligible if len(eligible) == 1 else []


def observe(root, local, mobile):
    isolated()
    if (root/'STOP').exists():
        raise ValueError('run stopped')
    host = os.environ.get('PAICO_E2E_HOST') or 'auto'
    bait = needles(local)
    api, owner = authorize(False)
    baseline = snapshot(api, owner)
    topics = {}
    with watch(api, owner, topics, bait, root) as events, browser(api.base, mobile, owner=owner) as ui:
        ui.wait('ready')
        start = time.time()
        print('W0：隔离登录后在指定节点建三位临时派派，建派完成输入 00。')
        while True:
            command = input('步号 [非卡点 note / 卡点 needs-you 或 bug / 紧急 stop]，清场后输入 clean：').split()
            if command == ['clean'] and topics:
                db = [int(n) for n in input('只读残留计数，空格隔开，未核留空：').split()]
                hosts = [read(root/f'host-{k}.jsonl') for k in 'AB']
                hosts = [h[-1] for h in hosts] if all(h and 0 <= time.time()-h[-1]['at'] < 60 for h in hosts) else []
                append(root/'cleanup.jsonl', cleanup(baseline, snapshot(api, owner), db, hosts))
                return
            if not command or len(command) > 2 or not re.fullmatch('0?[0-9]|1[0-2]', command[0]):
                continue
            step = int(command[0])
            severity = command[1] if len(command) > 1 else None
            if severity not in (None, 'note', 'needs-you', 'bug', 'stop') or (step and not topics):
                continue
            if severity in ('needs-you', 'bug', 'stop'):
                (root/'STOP').touch()
            events.snapshot()  # disconnects are not evidence of silence
            if step == 0:
                isolated(owner)
                bots = [b for b in api.get('/bots') if b['id'] not in baseline['bots']]
                nodes = host_candidates(api.get('/nodes'), owner, baseline['devices'], host)
                if nodes:
                    host = nodes[0]['node_id']
                state = dict(at=time.time(), start=start, bots=list(map(project, bots)), nodes=list(map(project, nodes)))
                if not nodes or any(not b.get('temporary') or b['user_id'] != owner or b['host_node_id'] != host for b in bots):
                    severity = 'stop'
                elif len(bots) != 3 or not all(b.get('setup_status') == 'ready' for b in bots):
                    severity = severity or 'bug'
            else:
                sid = input('本轮话题 ID：').strip()
                if sid not in topics:
                    print('话题未登记，请先在 W0 或上一个节点创建并登记。')
                    continue
                state = facts(api, sid, bait, root)
            if severity in ('bug','needs-you','stop') or state.get('leaks'):
                (root/'STOP').touch()
            checkpoint(root, events, state, ui.compare(), step, severity)
            if (root/'STOP').exists():
                raise RuntimeError('stop')
            # Register newly created topics before sending into them.
            with events._cv:
                events._bots = frozenset(b['id'] for b in bots)
            for b in bots:
                for s in api.get('/bots/'+b['id']+'/sessions')['items']:
                    if s['bot_id'] != b['id'] or s['id'] in baseline['sessions']:
                        raise PermissionError('scope')
                    topics[s['id']] = b['id']
                    events.watch(s['id'], b['id'])


def main():
    parser = argparse.ArgumentParser(prog='qa-orchestrator-probe')
    sub = parser.add_subparsers(dest='action', required=True)
    prep = sub.add_parser('prepare')
    prep.add_argument('--seed', type=int, default=secrets.randbits(96))
    live = sub.add_parser('observe')
    live.add_argument('--approved', action='store_true', required=True)
    live.add_argument('--mobile', action='store_true')
    host = sub.add_parser('sample')
    host.add_argument('--approved', action='store_true', required=True)
    host.add_argument('label', choices=['A','B','C'])
    host.add_argument('directory', type=Path)
    host.add_argument('pgid', type=int)
    host.add_argument('--seconds', type=int, default=40)
    sub.add_parser('scan').add_argument('--surface', choices=(*SURFACES,'actions'))
    report = sub.add_parser('report')
    report.add_argument('--metrics', type=json.loads, default={})
    report.add_argument('--account-window', nargs=2, metavar=('START','END'))
    args = parser.parse_args()
    root = run_dir()
    local = Path(__file__).resolve().parents[1]/'.local'/root.name
    if local.resolve() != local:
        raise ValueError('unsafe observer path')
    if args.action == 'prepare':
        data, manifest = generate(args.seed)
        local.mkdir(mode=0o700, parents=True)
        (local/'seed').write_text(str(args.seed))
        for key, body in data.items():
            (local/key).write_bytes(body)
        (root/'manifest.json').write_text(json.dumps(manifest, indent=2))
    elif args.action == 'observe':
        try:
            observe(root, local, args.mobile)
        except BaseException as error:
            (root/'STOP').touch()
            raise SystemExit('停止：'+type(error).__name__) from None
    elif args.action == 'scan':
        import sys
        scan(root, needles(local), args.surface, sys.stdin.buffer.read())
    elif args.action == 'sample':
        directory = args.directory
        if (args.pgid <= 1 or not directory.is_dir() or directory.resolve() != directory
                or directory == Path.home() or directory in ROOT.parents or ROOT in directory.parents or directory == ROOT):
            raise ValueError('dedicated external workspace required')
        known = set()
        start = time.monotonic()
        for tick in range(args.seconds*4):
            time.sleep(max(0, start + tick/4 - time.monotonic()))
            append(root/f'host-{args.label}.jsonl', sample(directory, args.pgid, known))
    else:
        clean = read(root/'cleanup.jsonl')
        metrics = dict(args.metrics, cleanup=clean[-1] if clean else [None]*3)
        if 'account' in metrics:
            parser.error('use --account-window for account usage')
        if args.account_window:
            metrics['account'] = account_usage(os.environ.get('PAICO_QA_USER_ID',''), *args.account_window)
        report = render(root, metrics, read(root/'human.jsonl'))
        (root/'score.md').write_text(report)
        (root/'meter.json').write_text(json.dumps(meter.summary(meter.calls(root)), indent=2))


if __name__ == '__main__':
    main()
