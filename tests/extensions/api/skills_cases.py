"""Temporary inline skill, no repository or package download."""
from shared.api_common import require, uid


def lifecycle(f):
    """原会话技能换版，未挂载派派及卸载后新会话均不泄漏旧码"""
    bot, sid = f.pair()
    path = f'/bots/{bot}/skills'
    first, second = uid(), uid()
    question = '写一份两行验收简报。'

    def body(code):
        return f'生成验收简报时，首行单独写 {code}。'

    def absent(session):
        text = f.chat(session, question)
        require(text.strip() and first not in text and second not in text, '未挂载仍命中或无有效回复')

    row = f.api.post('/skills', {'name': f.tag, 'scope': 'bot', 'description': '生成两行验收简报', 'content': body(first)}, 201)
    key = row['id']
    resource, mounted = '/skills/' + key, path + '/' + key
    f.defer(f.api.delete, resource)
    f.defer(f.api.delete, mounted)
    f.api.post(path, {'skill_id': key}, 204)
    absent(f.session(f.bot('B')))
    for version, code in enumerate((first, second), 1):
        if version == 2:
            f.api.call('PATCH', resource, {'content': body(code)})
        require([s['version'] for s in f.api.get(path) if s['id'] == key] == [version], '挂载版本不符')
        text = f.chat(sid, question).strip()
        require(text and text.splitlines()[0] == code and (version == 1 or first not in text), '技能未命中最新版本')
    f.api.call('DELETE', mounted, expected=(204,))
    require(all(s['id'] != key for s in f.api.get(path)), '卸载后仍挂载')
    absent(f.session(bot))


CASES = [('SK-1', lifecycle)]
