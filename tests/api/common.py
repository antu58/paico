"""Isolated HTTP fixtures. Only static check labels and numbers reach the report."""
import base64
import hmac
import json
import re
import math
import os
import secrets
import time
from contextlib import contextmanager
from pathlib import Path
from urllib.error import HTTPError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

ROOT = Path(__file__).resolve().parents[2]
API = '/api/v1'
ACCOUNT = re.compile(r'key_[a-f0-9]{32}|oauth_(?:openai-codex|anthropic|github-copilot|kimi-coding|xai|openrouter|google)')
ACTIVE = {'queued', 'running', 'waiting_user'}


class Check(Exception):
    """Only pass literal, public labels here, never response or input text."""


class WaitExpired(Check):
    pass


class Partial(Check):
    """A required measurement is unavailable, not a pass."""


class Blocked(Partial):
    """A missing prerequisite must be supplied before retrying."""


def require(ok, label):
    if not ok:
        raise Check(label)


def uid():
    return secrets.token_hex(16)


def external(name):
    path = Path(os.environ[name]).resolve(strict=True)
    require(ROOT not in path.parents and path.is_file(), '需要仓库外的普通文件')
    return json.loads(path.read_text(encoding='utf-8'))


def validate_options():
    engine = os.getenv('PAICO_E2E_ENGINE')
    require(engine in (None, 'agy') or ACCOUNT.fullmatch(engine), '模型账号参数无效')
    timeout = int(os.getenv('PAICO_E2E_TIMEOUT', '180'))
    require(1 <= timeout <= 3600, '超时参数无效')
    base = os.getenv('PAICO_E2E_BASE_URL', '').rstrip('/')
    if base:
        u = urlsplit(base)
        require(u.scheme == 'https' and u.hostname and u.username is None and
                not (u.path or u.query or u.fragment) and u.port != 0, '需要 HTTPS 网关源站')
    return base, timeout, engine


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


class Client:
    def __init__(self, base, pat, timeout):
        self.base, self.pat, self.timeout = base, pat, timeout
        self.opener = build_opener(NoRedirect())
        self.target = None
        self.expires = 0

    @classmethod
    def configured(cls):
        base, timeout, _ = validate_options()
        missing = [k for k in ('PAICO_E2E_BASE_URL', 'PAICO_E2E_AUTH_FILE') if not os.getenv(k)]
        if os.getenv('PAICO_E2E_ISOLATED') != '1':
            missing.append('PAICO_E2E_ISOLATED')
        if missing:
            raise Blocked('缺少 ' + '、'.join(missing) + '；请确认独立 HTTPS 栈并安全注入专用主人授权，勿发送凭据')
        try:
            pat = external('PAICO_E2E_AUTH_FILE')['personal_access_token']
            require(isinstance(pat, str) and pat.strip(), '外部凭据格式无效')
        except (Check, KeyError, OSError, ValueError, TypeError):
            raise Blocked('请在仓库外重新配置专用主人授权文件') from None
        return cls(base, pat, timeout)

    def open(self, request, expected):
        try:
            response = self.opener.open(request, timeout=self.timeout)
        except HTTPError as error:
            response = error
        if response.status not in expected:
            response.close()
            raise Check(f'HTTP {int(response.status)}，预期 {"/".join(map(str, expected))}')
        return response

    def authorization(self):
        now = time.monotonic()
        if now >= self.expires:
            form = urlencode({
                'grant_type': 'urn:identity:params:oauth:grant-type:personal_access_token',
                'personal_access_token': self.pat, 'client_id': 'skiff-client',
                'resource': self.base + '/api/skiff', 'scope': 'openid profile skiff.access',
            }).encode()
            with self.open(Request(self.base + '/oauth2/token', form), (200,)) as r:
                data = json.load(r)
            require(set(data.get('scope', '').split()) == {'openid', 'profile', 'skiff.access'}, '业务票据权限不符')
            ttl = float(data['expires_in'])
            token = data['access_token']
            require(math.isfinite(ttl) and ttl > 0 and isinstance(token, str) and token,
                    'OAuth2 换票无效')
            self.expires = now + ttl - min(60, ttl / 2)
            self.token = token
        return 'Bearer ' + self.token

    def call(self, method, path, body=None, expected=(200,), *, public_headers=None,
             no_store=False, error_json=False):
        # Signed webhook deliveries never carry an owner credential.
        headers = {'Content-Type': 'application/json', 'Accept': 'application/json'}
        if public_headers is None:
            headers['Authorization'] = self.authorization()
        else:
            headers.update(public_headers)
        if body is not None and not isinstance(body, bytes):
            body = json.dumps(body, ensure_ascii=False).encode()
        request = Request(self.base + API + path, body, headers, method=method)
        with self.open(request, expected) as r:
            if no_store:
                require('no-store' in [s.strip() for s in r.headers.get('Cache-Control', '').lower().split(',')],
                        '缺少 no-store')
            if (r.status >= 400 and not error_json) or r.status == 204:
                return None
            return json.load(r)

    def get(self, path):
        return self.call('GET', path)

    def post(self, path, body, *codes):
        return self.call('POST', path, body, codes or (200,))

    def delete(self, path):
        self.call('DELETE', path, expected=(204, 404))

    @contextmanager
    def preferences(self, engine):
        # Set the target only on disposable Pais, never on the owner's defaults.
        model = os.getenv('PAICO_E2E_MODEL')
        self.target = None
        if engine or model:
            view = self.get('/cloud/agents')
            old = view.get('chat') or {}
            account = 'oauth_google' if engine == 'agy' else engine or old.get('account_id')
            selected = next((x for x in view['accounts'] if x['id'] == account), None)
            if not account or not selected or selected['status'] != 'ready' or not ACCOUNT.fullmatch(account):
                raise Blocked('请在管理台确认所选服务提供商已就绪')
            models = self.get('/cloud/agents?account_id=' + account)['models']
            if not model and account == old.get('account_id'):
                model = old.get('model')
            model = model or selected.get('model') or (models[0]['id'] if len(models) == 1 else None)
            if not model or not any(x['id'] == model for x in models):
                raise Blocked('请明确指定可用的 PAICO_E2E_MODEL')
            self.target = {'account_id': account, 'model': model}
        try:
            yield
        finally:
            self.target = None


class Fixture:
    def __init__(self, api):
        self.api = api
        self.tag = 'e2e-' + uid()[:16]
        self.bots, self.sessions, self.handles = set(), {}, set()
        self.projects = set()
        self.unconfirmed = set()
        self.prior_secrets = None
        self.callbacks, self.metrics = [], []
        self.sent = set()

    def defer(self, fn, *args):
        self.callbacks.append((fn, args))

    def until(self, fn, label, seconds=None):
        end = time.monotonic() + (seconds or self.api.timeout)
        while True:
            result = fn()
            if result:
                return result
            if time.monotonic() >= end:
                raise WaitExpired(label)
            time.sleep(1)

    def bot(self, suffix='A'):
        name = self.tag + suffix
        self.unconfirmed.add(name)
        data = self.api.post('/bots', {'name': name, 'persona':
                             '隔离测试派派。只做指定测试，设备仅用云电脑，不改文件或配置。'}, 201)
        self.bots.add(data['id'])
        self.unconfirmed.remove(name)
        if self.api.target:
            row = self.api.call('PATCH', '/bots/' + data['id'], {'chat': self.api.target})
            require(row.get('chat') == self.api.target, '临时派派模型回读不一致')
        return data['id']

    def session(self, bot):
        sid = self.api.post(f'/bots/{bot}/sessions', {'title': self.tag}, 201)['id']
        self.sessions[sid] = bot
        return sid

    def pair(self):
        bot = self.bot()
        return bot, self.session(bot)

    def messages(self, sid):
        return self.api.get(f'/sessions/{sid}/messages')['items']

    def send(self, sid, message):
        ack = self.api.post(f'/bots/{self.sessions[sid]}/chat', {
            'session_id': sid, 'message': message, 'client_message_id': uid(),
            'delivery': 'queue'}, 200, 202)
        self.sent.add(ack['message_id'])
        return ack

    def verify_execution(self):
        if self.api.target and self.sent:
            actual = self.evidence('executions', self.sent)
            require(all(row == self.api.target for row in actual), '独立执行记录与指定模型不符')

    def reply(self, sid, mid, heartbeat=None):
        def find():
            if heartbeat:
                heartbeat()
            rows = self.messages(sid)
            turn = None
            for row in rows:
                if row['id'] == mid:
                    require(row['status'] != 'failed', '消息投递失败')
                    turn = row.get('turn_id')
                elif row.get('reply_to_message_id') == mid and row['role'] == 'assistant':
                    require(row['status'] != 'failed', '消息回复失败')
                    if row['status'] == 'sent':
                        return row
            # A card can be the only output. Do not mistake an in-flight card for completion.
            if turn:
                card = next((m for m in rows if m.get('activity_turn_id') == turn and
                             (m.get('secret_export_card') or m.get('task_card'))), None)
                if card:
                    sessions = self.api.get(f'/bots/{self.sessions[sid]}/sessions')['items']
                    if any(s['id'] == sid and s['active_turn_id'] != turn for s in sessions):
                        return card
        reply = self.until(find, '等待本轮回复超时')
        if self.api.target:
            self.sent.add(mid)
            sessions = self.api.get(f'/bots/{self.sessions[sid]}/sessions')['items']
            row = next((s for s in sessions if s['id'] == sid), {})
            require(row.get('chat_engine') == self.api.target['account_id']
                    and row.get('chat_model') == self.api.target['model'], '会话实际模型与指定目标不符')
        return reply

    def chat(self, sid, message):
        return self.reply(sid, self.send(sid, message)['message_id'])['content']

    def memory(self, bot):
        return self.api.get(f'/bots/{bot}/memory')['content']

    def tasks(self, sid):
        return self.api.get('/tasks?status=all&session_id=' + sid)['tasks']

    def cards(self, task):
        return self.api.get('/tasks?before_card=0&task_id=' + task)['cards']

    def workers(self, sid):
        return [w for w in self.api.get('/workers') if w.get('session_id') == sid]

    def terminal(self, worker, expected='succeeded'):
        def finished():
            row = self.api.get('/workers/' + worker['id'])
            return row if row['status'] not in ACTIVE else None
        row = self.until(finished, '设备未结束')
        require(row['status'] == expected, '设备终态不符')
        return row

    def schedule(self, sid, goal):
        key = uid()[:10]
        self.chat(sid, f'在本会话为自己新建一条每隔 24 小时的周期规则，内容为「{key} {goal}」。现在不执行。')
        rules = [r for r in self.api.get('/schedules')['schedules']
                 if r['creator_bot_id'] == self.sessions[sid] and key in r['content']]
        require(len(rules) == 1 and rules[0]['session_id'] == sid and
                rules[0]['schedule_kind'] == 'interval', '周期规则未绑定本会话')
        return rules[0]

    def run_rule(self, rule):
        self.api.post('/schedules/' + rule['id'] + '/run', {}, 202)

        def finished():
            row = next(r for r in self.api.get('/schedules')['schedules'] if r['id'] == rule['id'])
            return row if row['last_run_at'] != rule['last_run_at'] and not row['running_at'] else None
        result = self.until(finished, '周期执行未结束')
        require(result['last_run_status'] == 'succeeded', '周期执行失败')
        return result

    def webhook(self, bot, mode, goal, *, replay=False):
        path = f'/bots/{bot}/connectors'
        hook = self.api.post(path, {'name': self.tag, 'trust_mode': mode, 'kind': 'webhook',
                             'adapter': 'standard', 'inbound_enabled': True, 'enabled': True}, 201)
        self.defer(self.api.delete, path + '/' + hook['id'])
        key = base64.b64decode(hook['inbound_secret'].removeprefix('whsec_'), validate=True)
        require(hook['trust_mode'] == mode, '入口信任模式不符')
        delivery, stamp = uid(), str(int(time.time()))
        body = json.dumps({'text': goal}, ensure_ascii=False).encode()
        mac = hmac.digest(key, f'{delivery}.{stamp}.'.encode() + body, 'sha256')
        headers = {'webhook-id': delivery, 'webhook-timestamp': stamp,
                   'webhook-signature': 'v1,' + base64.b64encode(mac).decode()}
        prior = {r['id'] for r in self.bot_tasks(bot)}
        endpoint = '/webhooks/inbound/' + hook['config']['public_id']
        ack = self.api.call('POST', endpoint, body, (202,), public_headers=headers)
        if replay:
            retry = self.api.call('POST', endpoint, body, (202,), public_headers=headers)
            require(ack['deduplicated'] is False and retry == dict(ack, deduplicated=True),
                    '同一投递未返回唯一原回执')
        # The accepted session is the connector thread, not the owner's admission session.
        tasks = [t for t in self.bot_tasks(bot) if t['id'] not in prior]
        require(len(tasks) == 1 and tasks[0]['bot_id'] == bot, '一次入站必须只有一个新任务')
        if replay:
            require(ack['task_id'] == tasks[0]['id'], '重投未绑定原任务')
        self.sessions[tasks[0]['session_id']] = bot
        return tasks[0]

    def bot_tasks(self, bot):
        return self.api.get('/tasks?status=all&bot_id=' + bot)['tasks']

    def approval(self, task, choice):
        sid = task['session_id']
        cards = [m['question_card'] for m in self.messages(sid)
                 if (m.get('question_card') or {}).get('decision_kind') == 'admission']
        require(len(cards) == 1 and cards[0]['task_id'] == task['id'] and
                task['status'] == 'needs-you' and not self.workers(sid) and
                not self.cards(task['id']), '待批原卡或执行隔离不符')
        card = cards[0]
        path = f"/sessions/{sid}/approvals/{card['approval_id']}"
        body = {'task_id': task['id'], 'activity_id': card['activity_id'], 'decision': choice}
        result = self.api.post(path, body)
        require(result['status'] == {'allow': 'allowed', 'deny': 'denied'}[choice], '审批结果不符')
        self.api.post(path, body, 409)
        self.settled(task, 'done' if choice == 'allow' else 'canceled')
        require(bool(self.cards(task['id'])) == (choice == 'allow'), '审批与实际执行不符')

    def settled(self, task, expected='done'):
        task_id = task.get('task_id') or task['id']

        def finished():
            row = next(t for t in self.tasks(task['session_id']) if t['id'] == task_id)
            return row if row['status'] in ('done', 'canceled') else None
        require(self.until(finished, '任务未结束')['status'] == expected, '任务终态不符')

    def evidence(self, field, ids, *, optional=False):
        if os.getenv('PAICO_E2E_EVIDENCE_FILE'):
            try:
                values = external('PAICO_E2E_EVIDENCE_FILE').get(field, {})
            except (Check, OSError, ValueError, AttributeError):
                raise Blocked('请修复仓库外的只读计量文件') from None
            if isinstance(values, dict) and ids and all(i and i in values for i in ids):
                return [values[i] for i in ids]
        if not optional:
            raise Blocked('请接入只读计量观测器并补跑，缺少 ' + field)

    def cleanup(self):
        errors = []

        def attempt(fn, *args):
            try:
                return fn(*args)
            except Exception:
                errors.append(True)
                return []

        for fn, args in reversed(self.callbacks):
            attempt(fn, *args)
        if self.unconfirmed:
            for row in attempt(self.api.get, '/bots'):
                if row['name'] in self.unconfirmed:
                    self.bots.add(row['id'])
        if self.bots:
            for bot in self.bots:
                rows = attempt(self.api.get, f'/bots/{bot}/sessions') or {}
                for row in rows.get('items', []):
                    if row['bot_id'] == bot:
                        self.sessions[row['id']] = bot
            for sid in self.sessions:
                attempt(self.api.post, f'/sessions/{sid}/stop', {'scope': 'all', 'cancel_queued': True}, 200, 404)
            for w in attempt(self.api.get, '/workers'):
                if w['bot_id'] in self.bots and w['status'] in ACTIVE:
                    attempt(self.api.post, '/workers/' + w['id'] + '/cancel', {}, 200, 404, 409)
            for c in (attempt(self.api.get, '/collaborations') or {}).get('items', []):
                if c['from_bot_id'] in self.bots and c['status'] in ACTIVE:
                    attempt(self.api.post, '/collaborations/' + c['id'] + '/cancel', {}, 200, 404, 409)
            for r in (attempt(self.api.get, '/schedules') or {}).get('schedules', []):
                if r['creator_bot_id'] in self.bots:
                    attempt(self.api.delete, '/schedules/' + r['id'])
            for bot in self.bots:
                for t in attempt(self.bot_tasks, bot):
                    if t['bot_id'] == bot and t['status'] not in ('done', 'canceled'):
                        attempt(self.api.call, 'PATCH', '/tasks/' + t['id'], {'status': 'canceled'}, (200, 404))
        for project in self.projects:
            attempt(self.api.delete, '/projects/' + project)
        if self.handles:
            for row in attempt(self.api.get, '/secrets'):
                # secrets.save may have committed under a misspelled handle before a timeout.
                newly_granted = (self.prior_secrets is not None and row['id'] not in self.prior_secrets
                                 and len(row.get('authorized_bot_ids', [])) == 1
                                 and row['authorized_bot_ids'][0] in self.bots)
                if row['handle'] in self.handles or newly_granted:
                    attempt(self.api.delete, '/secrets/' + row['id'])
        for sid in self.sessions:
            attempt(self.api.delete, '/sessions/' + sid)
        for bot in self.bots:
            attempt(self.api.delete, '/bots/' + bot)
        require(not errors, '清理未完成，请核对隔离账号')
