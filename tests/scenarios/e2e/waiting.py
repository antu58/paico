"""S08 control and counterexample with the same foreground turn in an offline Web build."""
import os
import subprocess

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


def replay(tmp, cache, result):
    web = tmp / 'src/apps/web'
    env = dict(HOME=str(tmp), PATH=os.environ['PATH'], TMPDIR=str(tmp), CI='1', npm_config_cache=cache,
               npm_config_logs_dir=str(tmp), npm_config_offline='true', npm_config_update_notifier='false',
               VITE_MODE='remote', VITE_API_BASE='/')
    for cmd in (['npm', 'ci', '--offline', '--include=dev', '--ignore-scripts', '--no-audit', '--no-fund'],
                ['node', 'node_modules/vite/bin/vite.js', 'build']):
        subprocess.run(cmd, cwd=web, env=env, capture_output=True, check=True, timeout=180)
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
