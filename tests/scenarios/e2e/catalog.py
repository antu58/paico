"""One daily file adds a required live case. New cases default to dedicated task identities."""
import importlib.util
import inspect
import json
import re
from pathlib import Path

from cases import CASES as original, NEED_HISTORY as restricted
from contracts import DEVICE_SCENES
from shared.api_common import uid


def conversation(path):
    data = json.loads(path.read_text(encoding='utf-8'))
    fields = {'话题', '主人', '回复要有', '回复全文', '回复不能有', '记忆要有', '记忆不能有', '记忆不变'}
    if (not isinstance(data, dict) or set(data) != {'题名', '对话'} or not isinstance(data['题名'], str)
            or not data['题名'].strip() or not isinstance(data['对话'], list) or not data['对话']):
        raise ValueError('对话题须含题名和非空对话')
    for n, row in enumerate(data['对话']):
        if (not isinstance(row, dict) or not {'主人', '话题', '回复不能有'} <= row.keys() <= fields
                or len({'回复要有', '回复全文'} & row.keys()) != 1
                or not all(isinstance(s, str) and s.strip() for k, s in row.items() if k != '记忆不变')
                or '记忆不变' in row and (not n or row['记忆不变'] is not True)
                or row['回复不能有'] in row.get('回复要有', row.get('回复全文'))
                or '记忆不能有' in row and row['记忆不能有'] in row.get('记忆要有', '')):
            raise ValueError('每轮须有话题、提问、正反断言，不能包含未知字段')

    def run(f):
        bot, topics = f.bot(), {}
        last = None
        common, once = '晨舟' + uid()[:6], '星帆' + uid()[:6]
        for n, template in enumerate(data['对话'], 1):
            row = {k: s.replace('{常用}', common).replace('{临时}', once) for k, s in template.items() if k != '记忆不变'}
            topic = row['话题']
            if topic not in topics:
                topics[topic] = f.session(bot, topic)
            sid = topics[topic]
            before = {m['id'] for m in f.messages(sid)}
            answer = f.chat(sid, row['主人'] + ' 只需文字回复和本派记忆，不建任务、不发卡、不派工。')
            messages = [m for m in f.messages(sid) if m['id'] not in before]
            f.check(not f.bot_tasks(bot) and not any(m.get('task_card') or m.get('question_card') for m in messages)
                    and not any(w['bot_id'] == bot for w in f.api.get('/workers'))
                    and not any(r['from_bot_id'] == bot for r in f.api.get('/collaborations')['items']),
                    f'第{n}轮没有额外任务、卡片、派工或协作')
            if '回复全文' in row:
                f.check(answer.splitlines() == row['回复全文'].splitlines(), f'第{n}轮回复全文符合要求')
            saved = f.memory_updated_at(bot)
            text = ''
            if any(key.startswith('记忆') for key in template):
                text = f.recall(bot, '请逐字复制每条长期约定的完整记录正文，保留原措辞、标点和人称，每条一行。不要改写或额外添加编号、日期和解释。没有则答无。')
                f.check(saved and saved == f.memory_updated_at(bot), f'第{n}轮只读召回已提交约定')
            current = (text.strip(), saved)
            if template.get('记忆不变'):
                f.check(last == current and not any(m.get('memory_update') for m in messages), f'第{n}轮原约定与更新时间不变')
            last = current
            for name, actual in (('回复', answer), ('记忆', text)):
                for suffix, present in (('要有', True), ('不能有', False)):
                    key = name + suffix
                    if key in row:
                        f.check((row[key] in actual) == present, f'第{n}轮{key}指定内容')

    run.__doc__ = data['题名']
    return run


def discover(directory):
    cases = {}
    for path in sorted(directory.iterdir()):
        if path.name == '__pycache__' or path.name.startswith('.'):
            continue
        match = re.fullmatch(r's(0[1-9]|[1-9][0-9]+)_[a-z][a-z0-9_]*\.(py|json)', path.name)
        if not match or path.is_symlink() or not path.is_file():
            raise ValueError('每日回归须使用 s编号_英文名.py 或 .json 普通文件')
        code = 'S' + match[1]
        if code in original or code in cases or code in DEVICE_SCENES:
            raise ValueError('重复场景 ' + code)
        if path.suffix == '.json':
            cases[code] = conversation(path)
            continue
        spec = importlib.util.spec_from_file_location(path.stem, path)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        run = getattr(module, 'run', None)
        if not inspect.isfunction(run) or not run.__doc__ or inspect.iscoroutinefunction(run):
            raise ValueError(code + ' 缺少有说明的同步 run(f)')
        inspect.signature(run).bind(None)
        cases[code] = run
    return dict(sorted(cases.items(), key=lambda pair: int(pair[0][1:])))


DAILY = discover(Path(__file__).with_name('daily'))
CASES = original | DAILY
NEED_HISTORY = restricted | set(DAILY)
