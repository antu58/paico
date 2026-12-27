"""Project only registered sandbox topics into Chrome, without a login or original Pai."""
import json
import os
import re
import subprocess
from pathlib import Path

from sandbox import ROOT, guard


def projection(f, sid, active=False, topics=None, streaming=False):
    bot = f.sessions[sid]
    guard(bot in f.bots and sid not in f.baseline['sessions'], '禁止回放非本轮会话')
    sessions = [s for s in f.rows(bot) if s['is_main'] or (topics is None and s['id'] == sid)]
    if topics is not None:
        guard(all(f.sessions.get(s['id']) == s['bot_id'] == bot and s['id'] not in f.baseline['sessions']
                  for s in topics), '话题列表混入非本轮数据')
        sessions.extend(dict(s) for s in topics)
    current = next(s for s in sessions if s['id'] == sid)
    streams = [r for r in f.api.get('/workspace/streams')['streams'] if r['session_id'] == sid] if active else []
    if topics is None:
        current['messages'] = f.messages(sid)
    if active and (not current['active_turn_id'] or len(streams) != 1 or bool(streams[0].get('text')) != streaming
                   or streams[0]['turn_id'] != current['active_turn_id']
                   or any(m['role'] == 'assistant' and m['turn_id'] == current['active_turn_id']
                          for m in current['messages'])):
        return None
    name = next(name for name, key in f.names.items() if key == bot)
    fields = ('id', 'bot_id', 'session_id', 'task_id', 'status', 'created_at', 'updated_at')
    workers = [{k: w[k] for k in fields if k in w} for w in f.workers(sid)]
    return view_data(bot, name, sid, sessions, workers, f.tasks(sid), streams)


def view_data(bot, name, sid, sessions, workers, tasks, streams):
    for s in sessions:
        s.update(user_id='paperboat', topic_status=None if s['is_main'] else 'active')
    # Reuse the public, synthetic host fixture. No real device or account object enters Chrome.
    workspace = json.loads((ROOT / 'packages/protocol/testdata/host-v1/http.json').read_text())['complete']['body']
    workspace['bots'][0].update(id=bot, name=name, kind='member')
    workspace['nodes'][0]['host_bot_ids'] = [bot]
    workspace['onboarding'].update(first_bot_id=bot, first_session_id=next(s['id'] for s in sessions if s['is_main']))
    workspace.update(sessions=sessions, workers=[dict(w, task='') for w in workers],
                     tasks=tasks, skills=[], collaborations=[],
                     schedules=[], notifications=[], capabilities={'canvas': 1}, show_onboarding_guide=False)
    return dict(workspace=workspace, sid=sid, streams=streams)


def capture(origin, view, name, *, decision=None, canvas=None, theme='light', surface='chat', site=None):
    guard(re.fullmatch(r'S[0-9]{2,}-[a-z0-9-]+', name), '截图文件名不符')
    env = {k: os.environ[k] for k in ('PATH', 'NODE_PATH', 'HOME', 'TMPDIR') if k in os.environ}
    env['SKIFF_QA_DIR'] = os.environ.get('SKIFF_QA_DIR', os.environ['RUN_DIR'])
    data = dict(**view, origin=origin, name=name, theme=theme, decision=decision, surface=surface, site=site,
                canvas=canvas and dict(canvas, owner='paperboat'))
    proc = subprocess.run(['node', Path(__file__).with_name('render.cjs')], env=env,
                          input=json.dumps(data).encode(), capture_output=True, timeout=40, check=True)
    return json.loads(proc.stdout)


def render(f, view, name, **options):
    if view is None:
        return {}
    try:
        result = capture(f.api.base, view, name, **options)
    except (OSError, subprocess.SubprocessError, ValueError):
        f.record(name + ' 浏览器不可用', 0)
        return {}
    if result.get('stage') in ('open', 'topic', 'messages', 'decision', 'preview', 'chat', 'topics', 'tasks'):
        f.record(name + ' 未完成 ' + result['stage'], 0)
    return result
