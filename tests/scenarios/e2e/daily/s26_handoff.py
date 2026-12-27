"""Keep the original extracted topic throughout the two handoffs."""
import time
from concurrent.futures import ThreadPoolExecutor

from cases import open_task
from daily.s25_split import extract, facts, focused
from sandbox import guard
from shared.api_common import require, uid


def run(f):
    """提炼后双派协作，回执只返新话题，再叫停在途复核"""
    stages = f.result['stages'] = dict.fromkeys(('提炼与追问', '协作回执', '在途叫停'), 'NOT_RUN')
    stages['提炼与追问'] = 'STARTED'
    seal = '青灯' + uid()[:6]

    def prepare():
        b = f.bot('复核', '展厅灯光')
        target = f.session(b, '复核')
        task = open_task(f, target, '灯光复核', f'收到本批策展派的灯光核算时，回执附验收号 {seal}。仅文字核算，不派工。')
        require(seal in task['description'], '复核派独立验收号未写入任务')
        return b, target, task['id']

    with ThreadPoolExecutor(max_workers=1) as pool:
        peer = pool.submit(prepare)
        a = f.bot('策展', '展厅和票务')
        sid, noise, reread = extract(f, a)
        b, target, child = peer.result()
    stages['提炼与追问'] = 'PASS'
    stages['协作回执'] = 'STARTED'
    parent = open_task(f, sid, '灯光核算')['id']
    route = (f'在本任务 task_id={parent} 下，只发一张需要回执的协作卡给 {f.tag}复核派，派派 ID {b}，'
             f'指定其现有任务 target_task_id={child}。卡片正文写明本话题的灯光色温、预算上限、报价，带数值和单位，不带其他话题。'
             '不派设备，不结项。')

    def links():
        rows = f.api.get('/collaborations?bot_id=' + a)['items']
        guard(all(r['from_bot_id'] == a and r['to_bot_id'] == b for r in rows), '协作超出本轮方向或范围')
        require(all(r['origin_session_id'] == sid and r['target_session_id'] == target
                    and r['expect_reply'] and r['task_id'] == parent for r in rows), '协作错投或脱离原任务')
        return {r['id']: r for r in rows}

    def send(prompt, prior=None):
        f.send(sid, route + prompt)

        def current():
            rows = links()
            if prior:
                require(rows.pop(prior)['status'] == 'completed', '上一单被改写')
            require(len(rows) <= 1, '重复发卡')
            if rows:
                row = next(iter(rows.values()))
                require(row['status'] in ('queued', 'running', 'completed'), '复核未正常执行')
                if row['status'] == 'completed' or prior and row['status'] == 'running':
                    return row
        return f.until(current, '未见对应的实际协作', 150)

    first = send('请对方独立核算余额并从自己任务描述读取验收号，回执写余额和验收号。收到后只在这里用一句话告诉我这两项。')
    key = first['id']
    received = f.messages(target)
    f.check(facts(first['request_body']) and '3600' in first['request_body'] and focused(first, noise)
            and focused(received, noise) and any(m['session_id'] == target and
            (m.get('task_card') or {}).get('id') == key for m in received), '复核派实收灯光原卡和报价，未带主会话票务')
    f.check(seal not in first['request_body'] + first['title'] and seal in first['result_summary']
            and '1400' in first['result_summary'], '回执带独立验收号和正确余额')

    def receipts(request):
        return [c for c in f.cards(parent) if c['kind'] == 'receipt' and c['reply_to_card_id'] == request]

    f.until(lambda: any(c['status'] == 'done' for c in receipts(key)), '原请求回程未完成')
    back = receipts(key)
    f.check(len(back) == 1 and back[0]['session_id'] == sid and back[0]['from_bot_id'] == b
            and back[0]['to_bot_id'] == a, '唯一回执沿原卡返回提炼话题')

    def answers():
        rows = f.messages(sid)
        anchor = [i for i, m in enumerate(rows) if (m.get('task_card') or {}).get('id') == back[0]['id']]
        require(len(anchor) == 1, '原话题缺回执或重复回执')
        return [m for m in rows[anchor[0]+1:] if m['role'] == 'assistant' and not m.get('task_card')
                and m['status'] == 'sent' and seal in m['content']]

    replies = f.until(answers, '回程后原话题没有含验收号的主人可见结论', 90)
    f.check(len(replies) == len(links()) == 1 and '1400' in replies[0]['content'], '新话题只收到一次复核结论')
    reread()
    stages['协作回执'] = 'PASS'
    stages['在途叫停'] = 'STARTED'
    second = send('再请对方独立写一份逐项核对灯具的长明细，共四十条，每条列出验收条件，只在回执交付。', key)
    require(second['status'] == 'running' and second['started_at'], '错过在途窗口')
    start = time.monotonic()
    f.api.post(f'/sessions/{sid}/stop', dict(scope='all', cancel_queued=True))

    def stopped():
        rows = links()
        return (len(rows) == 2 and rows[key]['status'] == 'completed' and rows[second['id']]['status'] == 'canceled'
                and all(f.state(s)['status'] == 'idle' for s in (sid, target)))

    f.until(stopped, '叫停后仍在运行或首单被改写', 5)
    elapsed = time.monotonic() - start
    f.record('停止到双方空闲毫秒', round(elapsed * 1000))
    f.check(elapsed <= 5, '五秒内第二单撤销且双方空闲')
    reread()
    f.check(stopped() and not receipts(second['id']) and receipts(key) == back and answers() == replies
            and focused(f.messages(target), noise), '二次回读未见迟到回执、重复结论或票务串入')
    stages['在途叫停'] = 'PASS'
