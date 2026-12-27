"""Offline Web controls. These never replace a live conversation."""
import hashlib
import os
import subprocess
from datetime import datetime, timedelta, timezone
from pathlib import Path

from browser import capture, view_data


def sample(running):
    bot, main, sid, current, old, job, card, question, task = (f'{i:032x}' for i in range(1, 10))
    stamp = '2026-01-01T00:00:03Z'
    fields = dict(bot_id=bot, updated_at=stamp, created_at=stamp, last_message_at=stamp, last_message_preview='',
                  revision=3, unread_count=0, needs_you=False)
    home = dict(fields, id=main, title='主会话', status='idle', is_main=True, messages=[])
    activity = dict(id=job, task_id=task, task_code='T-001', kind='request', from_kind='pai', to_kind='device',
                    status='running', description='核对借阅卡', title='核对借阅卡', created_at=stamp,
                    created_seq=1, need_callback=True)
    request = dict(id=card, session_id=sid, role='assistant', status='sent', content='', position=1,
                   activity_turn_id=old, created_at='2026-01-01T00:00:01Z', task_card=activity)
    prompt = dict(id=question, session_id=sid, role='user', status='sent', turn_id=current,
                  content='我先问一句，借出了吗？', position=2, created_at=stamp)
    topic = dict(fields, id=sid, title='[回归沙箱]借还核对', is_main=False, status='running',
                 active_turn_id=current, turn_revision=2, messages=[request, prompt] if running else [prompt],
                 runtime_activity=dict(running=True, active_turn=True, running_workers=int(running)))
    worker = dict(id=job, bot_id=bot, session_id=sid, status='running', task_id=task,
                  created_at=stamp, updated_at=stamp)
    stream = dict(session_id=sid, bot_id=bot, turn_id=current, turn_revision=2, seq=0, text='')
    view = view_data(bot, '[回归沙箱]开发派', sid, [home, topic], [worker] if running else [], [], [stream])
    return view, [m['id'] for m in topic['messages']]


def controls(web, result):
    from daily.s16_managed import seal_choice

    view, _ = sample(False)
    view['streams'] = []
    topic = view['workspace']['sessions'][-1]
    topic.update(status='idle', active_turn_id=None, runtime_activity=dict(running=False, active_turn=False))
    mid, task, activity = (f'{i:032x}' for i in (20, 21, 22))
    reply = dict(topic['messages'][0], role='assistant', content='', id=mid, position=2)
    sid = topic['id']
    card = dict(id=mid, schema=1, title='云朵借阅卡', kind='artifact', versions=[])
    topic['messages'].append(dict(reply, resource_card=card))
    source = (Path(__file__).resolve().parents[1] / 'fixtures/card.html').read_text()
    rows = result['web_controls'] = {}
    for n in range(1, 4):
        if n == 2:
            source = source.replace('self:start', 'self:end')
        if n == 3:
            source = source.replace('gap:16px', 'gap:8px')
        size = len(source.encode())
        meta = dict(schema=1, kind='html', mode='standalone', complete=True, assets=[])
        card['rev'] = n
        card['versions'].append(dict(version=n, name='card.html', size_bytes=size, mime_type='text/html', canvas=meta))
        canvas = dict(schema=1, session_id=sid, message_id=mid, version=n, mode='standalone', assets=[], state={},
                      state_rev=0, delivered_rev=0, edit_id='', saved_at=None, surface=[], size_bytes=size, html=source,
                      sha256=hashlib.sha256(source.encode()).hexdigest(),
                      expires_at=(datetime.now(timezone.utc) + timedelta(minutes=4)).isoformat())
        key = 'v' + str(n)
        rows[key] = capture('https://paperboat.invalid', view, 'S16-control-' + key, surface='borrow',
                            canvas=canvas, site=str(web / 'dist'), theme='dark' if n == 2 else 'light')
    code = '纸帆12345'
    options = [dict(id='choice-0', label='月白封签', recommended=True), dict(id='choice-1', label='浅青封签')]
    q = dict(worker_id=activity, question_id=activity, kind='decision', title='验收', summary=code,
             options=options, allow_custom_input=True)
    decision = dict(kind='worker-decision', decision_kind='task-question', activity_id=activity, task_id=task,
                    target_kind='task', target_id=task, title='封签', description=code, worker_decision=q)
    row = dict(reply, id=activity, position=3, content=code, question_card=decision, card_status=None)
    topic.update(messages=[topic['messages'][0], row], needs_you=True)
    answer, label = seal_choice(row, task, code)
    choice = rows['choice'] = capture('https://paperboat.invalid', view, 'S16-control-choice',
                                      decision=dict(answer, label=label), site=str(web / 'dist'))
    print('S16 Web 夹具', rows)
    if any(r.get('stage') not in ('ok', 'interaction') for r in rows.values()):
        return 'BLOCKED'
    if not choice['matched'] or choice['enabled'] != 2:
        return 'FAIL'
    for n in range(1, 4):
        r = rows['v' + str(n)]
        if (r['stage'] != 'ok' or not (r['before'] and r['changed'] and r['reset'])
                or r['gap'] != (8 if n == 3 else 16) or r['position'] is None
                or not (r['right'] if n > 1 else 0 <= r['position'] <= 25)):
            return 'FAIL'
    return 'PASS'


def replay(tmp, cache, result, scene='S08'):
    web = tmp / 'src/apps/web'
    env = dict(HOME=str(tmp), PATH=os.environ['PATH'], TMPDIR=str(tmp), CI='1', npm_config_cache=cache,
               npm_config_logs_dir=str(tmp), npm_config_offline='true', npm_config_update_notifier='false',
               VITE_MODE='remote', VITE_API_BASE='/')
    for cmd in (['npm', 'ci', '--offline', '--include=dev', '--ignore-scripts', '--no-audit', '--no-fund'],
                ['node', 'node_modules/vite/bin/vite.js', 'build']):
        subprocess.run(cmd, cwd=web, env=env, capture_output=True, check=True, timeout=180)
    if scene == 'S16':
        return controls(web, result)
    cases = result['web'] = {}
    for running in (False, True):
        view, expected = sample(running)
        key = 'background' if running else 'foreground'
        row = capture('https://paperboat.invalid', view, 'S08-' + key, site=str(web / 'dist'))
        if row.get('stage') != 'ok':
            raise OSError
        cases[key] = dict(dots=row['dotCount'], order=row['order'] == expected, no_text=not row['text'])
    print('S08', cases)
    return 'PASS' if all(r['dots'] == 3 and r['order'] and r['no_text'] for r in cases.values()) else 'FAIL'
