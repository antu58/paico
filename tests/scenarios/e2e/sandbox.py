"""Dev identity, read-only baseline and the only mutating boundary in the suite."""
import hashlib
import json
import os
import re
import stat
import time
from pathlib import Path
from urllib.request import Request

from chat.api.verify import connect
from shared.api_common import ACTIVE, Blocked, Check, Fixture, ROOT, require, uid
from events import Events

PREFIX = '[回归沙箱]'
CLOSED = {'done', 'canceled'}
IDENTIFIER = re.compile('[a-f0-9]{32}')
SETUP_FAILURES = {
    'Setup timed out': '宿主应答超时',
    'Device disconnected during setup': '设备断开',
    'Setup interrupted by server restart': '初始化被服务重启中断',
    'Setup request failed': '宿主请求失败',
    'Profile generation failed or returned an invalid profile': '生成失败或返回的派派资料无效',
    'Setup interrupted or selected extensions are no longer available': '初始化中断或扩展失效',
    'Setup interrupted; retry on a ready device': '初始化中断',
}


class Unsafe(Check):
    """Stop the complete run, including on unverified cleanup."""


def guard(condition, reason):
    if not condition:
        raise Unsafe(reason)


def authorize(history, temporary=False):
    if os.getenv('PAICO_E2E_ISOLATED') or not all(os.getenv(k) for k in
            ('PAICO_E2E_AUTH_FILE', 'PAICO_DEV_ACCOUNT', 'PAICO_E2E_BASE_URL')):
        raise Blocked('需专用 dev 入口、预期账号及独立授权，禁止独占标记')
    path = Path(os.environ['PAICO_E2E_AUTH_FILE'])
    directory, info = path.parent.lstat(), path.lstat()
    guard(path == path.resolve(strict=True) and ROOT not in path.parents
          and stat.S_ISREG(info.st_mode) and info.st_nlink == 1
          and directory.st_uid == info.st_uid == os.getuid()
          and stat.S_IMODE(directory.st_mode) == 0o700 and stat.S_IMODE(info.st_mode) == 0o600,
          '授权路径、属主或权限不符')
    config = json.loads(path.read_text())
    guard(config['environment'] == 'skiff-dev' and config['account'] == os.environ['PAICO_DEV_ACCOUNT']
          and config['origin'] == os.environ['PAICO_E2E_BASE_URL']
          and config['token_endpoint'] == config['origin'] + '/oauth2/token',
          '授权环境、主体或入口不符')
    binding = 'PAICO_SCENARIO_TASK_ACCOUNT' if temporary else 'PAICO_SCENARIO_HISTORY_ACCOUNT'
    if history and config['account'] != os.getenv(binding):
        raise Blocked('任务实测仅限按保留策略单独授权的专用身份')
    api, _ = connect(require_model=False)
    with api.open(Request(api.base + '/api/me', headers={'Authorization': api.authorization()}), (200,)) as r:
        owner = json.load(r)['user_id']
    guard(bool(owner), '主体缺失')
    return api, owner


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, ensure_ascii=False).encode()).digest()


def keyed(rows, key='id'):
    result = {r[key]: digest(r) for r in rows}
    guard(len(result) == len(rows), '快照含重复对象')
    return result


def device_settings(nodes):
    fields = ('node_id', 'device_type', 'default_worker_engine', 'default_chat_engine',
              'default_worker_model', 'default_chat_model', 'effective_worker_model',
              'effective_chat_model', 'accepting_work', 'all_agents_disabled')
    return keyed([{k: row.get(k) for k in fields} for row in nodes if row.get('owned')], 'node_id')


def snapshot(api, owner):
    bots = api.get('/bots')
    guard(bots and all(b['user_id'] == owner for b in bots), '账号缺少已有派派或派派归属不符')
    sessions, memory = [], {}
    for b in bots:
        path = '/bots/' + b['id']
        # GET /topics elects a main session. Never use it on a pre-existing Pai.
        sessions.extend(api.get(path + '/sessions')['items'])
        page = api.get(path + '/memory')
        guard(hashlib.sha256(page['content'].encode()).hexdigest() == page['content_hash'], '记忆正文校验失败')
        memory[b['id']] = digest([page['content_hash'], b['memory_updated_at']])
    return dict(bots=keyed([{k: v for k, v in b.items() if k not in
                            ('online', 'host_online', 'availability')} for b in bots]),
                sessions=keyed(sessions), memory=memory, devices=device_settings(api.get('/nodes')),
                tasks=keyed(api.get('/tasks?status=all')['tasks']), workers=keyed(api.get('/workers')),
                collaborations=keyed(api.get('/collaborations')['items']),
                schedules=keyed(api.get('/schedules')['schedules']))


def compare(before, after, retained):
    result = {}
    for key, old in before.items():
        new = after[key]
        expected = old | (retained if key == 'tasks' else {})
        result[key] = dict(before=len(old), after=len(new), unchanged=expected == new)
    return result


def choose_host(nodes):
    selected = os.getenv('PAICO_E2E_HOST')
    eligible = [n for n in nodes if n.get('owned') and n.get('online') and n.get('ready_for_bots')
                and (n['node_id'] == selected if selected else n.get('is_cloud_pc'))]
    if len(eligible) != 1:
        raise Blocked('需唯一就绪云电脑或明确绑定的本人测试宿主')
    return eligible[0]


class Sandbox(Fixture):
    def __init__(self, api, owner, baseline, host, case, history, card, result, temporary=False):
        super().__init__(api)
        self.owner, self.baseline, self.host, self.case = owner, baseline, host, case
        self.history, self.card, self.result = history, card, result
        self.tag = PREFIX + case + '-' + uid()[:10]
        self.names, self.retained = {}, {}
        self.events = None
        self.temporary = temporary

    def record(self, label, count=1):
        self.result['evidence'][label] = count

    def check(self, ok, label):
        require(ok, label)
        self.record(label)
        self.result['checks'] = self.result.get('checks', 0) + 1

    def _owned(self, row):
        guard(IDENTIFIER.fullmatch(row['id']) and row['id'] not in self.baseline['bots']
              and row['user_id'] == self.owner and row['host_node_id'] == self.host['node_id']
              and row['name'] in self.names and self.names[row['name']] in (None, row['id']),
              '临时派派身份不符')
        self.names[row['name']] = row['id']
        self.bots.add(row['id'])

    def bot(self, role='开发'):
        name = self.tag + role + '派'
        guard(name not in self.names, '重复创建临时派派')
        self.names[name] = None
        scope = ('只与主人明确指名且同批次的临时派派协作。仅在主人明确要求时才建任务、发卡或使用云电脑。'
                 if self.history else '只做纯文字对话和本派派的记忆操作。禁止建任务、发卡、协作、操作任何设备。')
        purpose = (f'你是纸舟馆的{role}派。只处理这次虚构的借阅卡。' + scope +
                   '不得接触既有项目、其他派派和话题、账号、密钥或设备配置，不使用外部服务、扩展或定时任务，不外发。')
        body = dict(name=name, host_node_id=self.host['node_id'], purpose=purpose, idempotency_key=uid())
        if self.temporary:
            body['temporary'] = True
        row = self.api.post('/bots', body, 201)
        guard(row.get('name') == name, '新建派派名称不一致')
        self._owned(row)
        guard(not self.temporary or row.get('temporary') is True, '创建未确认临时保留策略')

        def ready():
            bot = self.api.get('/bots/' + row['id'])
            self._owned(bot)
            guard(not self.temporary or bot.get('temporary') is True, '临时策略回读不一致')
            if bot['setup_status'] == 'failed':
                reason = SETUP_FAILURES.get(bot.get('setup_error'), '未识别的原因')
                raise Blocked(f'临时派派初始化失败（{reason}）')
            return bot['setup_status'] == 'ready' and bot.get('online', True)
        self.until(ready, '临时派派初始化未就绪', 200)
        return row['id']

    def observe(self):
        def stream(path, timeout):
            headers = {'Authorization': self.api.authorization(), 'Accept': 'text/event-stream',
                       'X-Skiff-Notification-Features': 'chat-stream-v1,notice-v1'}
            return self.api.opener.open(Request(self.api.base + path, headers=headers), timeout=timeout)
        self.events = Events(stream, self.bots, self.owner).start()
        for sid, bot in self.sessions.items():
            self.events.watch(sid, bot)
        return self.events

    def register(self, bot, row):
        sid = row['id']
        guard(bot in self.bots and row['bot_id'] == bot and IDENTIFIER.fullmatch(sid)
              and sid not in self.baseline['sessions'] and self.sessions.setdefault(sid, bot) == bot,
              '话题不属本轮')
        if self.events:
            self.events.watch(sid, bot)
        return sid

    def session(self, bot, suffix='借阅'):
        guard(bot in self.bots, '禁止给原派派建话题')
        title = PREFIX + suffix + '-' + self.tag.removeprefix(PREFIX)
        row = self.api.post(f'/bots/{bot}/topics', {'title': title}, 201)
        guard(row['title'] == title and not row['is_main'], '话题标题或主会话标记不符')
        return self.register(bot, row)

    def rows(self, bot):
        guard(bot in self.bots, '仅限临时派派')
        return self.api.get(f'/bots/{bot}/sessions')['items']

    def state(self, sid):
        return next(r for r in self.rows(self.sessions[sid]) if r['id'] == sid)

    def send(self, sid, message, **options):
        bot = self.sessions[sid]
        guard(bot in self.bots and sid not in self.baseline['sessions'], '禁止写入原会话')
        body = dict(session_id=sid, message=message, client_message_id=uid(), delivery='queue')
        guard(set(options) <= {'delivery', 'explicit_queue', 'quoted_message_id'}, '越界的会话参数')
        ack = self.api.post(f'/bots/{bot}/chat', body | options, 200, 202)
        guard(ack['session_id'] == sid and ack['message']['session_id'] == sid
              and ack['message_id'] == ack['message']['id'], '消息没有归入原话题')
        self.sent.add(ack['message_id'])
        return ack

    def tasks(self, sid):
        bot = self.sessions[sid]
        rows = super().tasks(sid)
        guard(all(r['session_id'] == sid and r['bot_id'] == bot and r['id'] not in self.baseline['tasks']
                  for r in rows), '任务归属不符')
        guard(self.history or not rows, '保护模式出现永久任务')
        return rows

    def chat(self, sid, message):
        mid = self.send(sid, message)['message_id']
        row = self.reply(sid, mid)
        require(row['role'] == 'assistant' and row.get('reply_to_message_id') == mid
                and row['status'] == 'sent' and not row.get('interrupted'), '正式回复缺失或归属错误')
        if not self.history:
            self.tasks(sid)
        return row['content'].strip()

    def artifact(self, mid, version):
        guard(IDENTIFIER.fullmatch(mid) and type(version) is int and 1 <= version <= 50, '作品引用无效')
        url = self.api.base + f'/api/v1/message-resources/{mid}/versions/{version}'
        with self.api.open(Request(url, headers={'Authorization': self.api.authorization()}), (200,)) as response:
            body = response.read(65537)
        require(0 < len(body) <= 65536, '作品长度异常')
        return body

    def cleanup(self):
        if self.events:
            try:
                self.events.close()
            except Exception:
                self.record('关闭事件流异常')
            self.record('SSE 事件', len(self.events.partial()))
        self.record('主人投递', len(self.sent))
        # A lost POST or DELETE response is reconciled by exact random name and owner, never prefix alone.
        for attempt in range(4):
            try:
                existing = self.api.get('/bots')
                ours = [r for r in existing if r['name'] in self.names or r['id'] in self.bots]
                for row in ours:
                    self._owned(row)
                if None in self.names.values() and attempt < 3:
                    time.sleep(1 + attempt)
                    continue
                for row in ours:
                    bot = row['id']
                    for session in self.rows(bot):
                        sid = self.register(bot, session)
                        if session['status'] == 'running' or session.get('needs_you'):
                            self.api.post(f'/sessions/{sid}/stop', dict(scope='all', cancel_queued=True), 200, 404)
                if ours:
                    for r in self.api.get('/workers'):
                        if r['bot_id'] in self.bots and r['status'] in ACTIVE:
                            guard(r['id'] not in self.baseline['workers'], '不能停止既有作业')
                            self.api.post('/workers/' + r['id'] + '/cancel', {}, 200, 404, 409)
                    for r in self.api.get('/collaborations')['items']:
                        if r['from_bot_id'] in self.bots and r['status'] in ACTIVE:
                            guard(r['to_bot_id'] in self.bots and r['id'] not in self.baseline['collaborations'],
                                  '协作出现测试范围外的接收方或编号')
                            self.api.post('/collaborations/' + r['id'] + '/cancel', {}, 200, 404, 409)
                for row in ours:
                    bot = row['id']
                    for task in self.bot_tasks(bot):
                        guard(task['bot_id'] == bot and task['id'] not in self.baseline['tasks'], '清理遇到非本轮任务')
                        if task['status'] not in CLOSED:
                            self.api.call('PATCH', '/tasks/' + task['id'],
                                          dict(status='canceled', expected_version=task['version']))
                    self.api.delete('/bots/' + bot)  # Includes the protected main session and all topics.
                remaining = self.api.get('/bots')
                require(not any(r['id'] in self.bots or r['name'] in self.names for r in remaining),
                        '临时派派仍在列表')
                tasks = [r for b in self.bots for r in self.bot_tasks(b)]
                guard(not tasks or self.history and not self.temporary, '未获准保留永久任务')
                guard(all(r['bot_id'] in self.bots and r['id'] not in self.baseline['tasks']
                          and r['status'] in CLOSED and re.fullmatch('T-[0-9]+', r['code']) for r in tasks),
                      '本轮任务未终结或归属异常')
                self.retained = keyed(tasks)
                self.result['retained'] = sorted(r['code'] for r in tasks)
                self.record('回收派派', len(self.bots))
                self.record('回收话题含主会话', len(self.sessions))
                return
            except Unsafe:
                raise
            except Exception:
                if attempt == 3:
                    raise Unsafe('无法确认本轮清场，停止后续写入') from None
                time.sleep(1 + attempt)
