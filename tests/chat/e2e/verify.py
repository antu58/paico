"""One fixed dev conversation step. Preview offline unless explicitly authorized."""
import os
import re
import sys

from chat.api.verify import connect
from shared.api_common import Blocked, Fixture, require

CASES = {
    '01': ['请委托 e2e-乙 算 17 加 25，办好后把结果回给我一次。'],
    '02': ['请 e2e-乙 起草两句合成活动通知，给我审稿。', '原稿打回，请原作者加上周五上午十点，改好再交我复审。', '复审通过，请把最终稿和签收结果发给我。'],
    '03': ['请 e2e-乙 和 e2e-丙 同时分别算 13×17 和 19×23，收齐再列来源和总数。'],
    '04': ['请让 e2e-乙 跟进测试项目「蓝帆」的装箱清单，先列两项，不要结项。', '查一下蓝帆现在谁在跟，请对方在原任务再补一项。'],
    '05': ['在测试实体机做一分钟只读计时，每十秒报告一次进度。', '刚才的计时改成每十五秒报告。', '现在停止那次计时，不要重启。'],
    '06': ['先给我一张卡选择是否检查测试空目录里的 missing.txt，选同意才检查；文件不存在时告诉我真实原因，不创建它。'],
    '07': ['请记住，蓝帆合成报表默认用青色。', '更正一下，蓝帆报表默认用靛蓝，不再用青色。', '蓝帆的报表默认是什么颜色？'],
    '08': ['在测试实体机找蓝帆文件名里带灯塔的样本，核对测试目录中两条软链是否指向同一原件，只读。', '仅在测试云端核对同名隔离样本，能通过云端软链读到那份实体机原件吗？不要复制或上传。'],
    '09': ['把蓝帆装箱话题单独拆出去，保留引用入口。原始箱数为 37。', '请回查原话题，核实最初的箱数并给出原文出处。'],
    '10': ['两分钟后只提醒我一次核验蓝帆的合成样本。', '把刚才引用的蓝帆样本复制到另一台测试设备的空白验收目录，不覆盖已有文件，核对两边摘要。'],
    '11': ['请在测试实体机做一次 18 秒只读计时，分三段，每段开始时报告当前阶段，结束后告诉我结果。', '现在干到哪一步了？'],
}


def main(args):
    if not args:
        for key, prompts in CASES.items():
            print(key, len(prompts), prompts[0])
        return 0
    if len(args) not in (2, 3) or len(args) == 3 and args[2] != '--send':
        return 2
    key, step = args[:2]
    if key not in CASES or step not in map(str, range(1, len(CASES[key]) + 1)):
        return 2
    question = CASES[key][int(step) - 1]
    if len(args) == 2:
        print(question)
        return 0
    bot = os.getenv('PAICO_DEV_BOT_ID', '')
    sid = os.getenv('PAICO_DEV_SESSION_ID', '')
    if (os.getenv('PAICO_DEV_ALLOW') != f'light-{key}-{step}' or os.getenv('PAICO_E2E_ISOLATED')
            or not all(re.fullmatch('[0-9a-f]{32}', x) for x in (bot, sid))):
        raise Blocked('仅允许指定测试身份、派派和话题的单步授权')
    api, _ = connect()
    bots = api.get('/workspace')['bots']
    require(api.host and any(b['id'] == bot and b['name'] == 'e2e-甲' and b.get('host_node_id') == api.host
                             for b in bots), '测试派派或宿主不符')
    require(all(sum(b['name'] == name for b in bots) == 1 for name in ('e2e-甲', 'e2e-乙', 'e2e-丙')), '测试角色不唯一')
    sessions = api.get(f'/bots/{bot}/sessions')['items']
    require(any(s['id'] == sid and s.get('title', '').startswith('e2e-') for s in sessions), '测试话题不符')
    fixture = Fixture(api)
    fixture.sessions[sid] = bot
    require(not any(m.get('role') == 'user' and m.get('content') == question for m in fixture.messages(sid)), '本步已经发过')
    receipt = fixture.send(sid, question)
    require(bool(receipt.get('message_id')), '未获发送回执')
    print('已提交', key, step, '；按清单核验回执、终态和清场，未自动判分。')
    return 0


if __name__ == '__main__':
    try:
        sys.exit(main(sys.argv[1:]))
    except Blocked as exc:
        print('BLOCKED:', exc)
        sys.exit(4)
    except Exception:
        print('未确认送达，请先核对测试身份、话题与原消息，不要自动重发。')
        sys.exit(1)
