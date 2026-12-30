"""Offline counterexamples. No OAuth, live API, browser or model."""
import contextlib
import hashlib
import io
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch

import verify
from contracts import checks, summarize
from catalog import CASES, DAILY, NEED_HISTORY, discover
from cases import canvas, failure_notice, job_result, model, pending_archive, streaming, thinking
from browser import projection
from waiting import sample
from daily.s16_managed import chain, seal_choice
from daily.s25_split import facts, focused
from daily import s26_handoff
from sandbox import PREFIX, Sandbox, Unsafe, authorize, compare, device_settings, keyed
from shared.api_common import Blocked, Check, Partial, require, uid


class Selection(unittest.TestCase):
    def test_background_worker_keeps_redacted_text_field(self):
        view, _ = sample(True)
        worker, = view['workspace']['workers']
        self.assertEqual(worker['task'], '')

    def test_no_ref_expressions_or_remote_inputs_for_trial_merge(self):
        with patch('contracts.output') as run, contextlib.redirect_stderr(io.StringIO()):
            for candidate in ('HEAD', '../branch', 'abc', 'f' * 41, 'HEAD~1', 'a1234567:server'):
                with self.assertRaises(SystemExit):
                    verify.main(['--local', '--scene', 'revision', '--merge-with', candidate])
            run.assert_not_called()

    def test_preview_and_invalid_arguments_never_authorize(self):
        with patch.object(verify, 'authorize') as auth, contextlib.redirect_stderr(io.StringIO()):
            for args in ('--list', '--dry-run --all'):
                with contextlib.redirect_stdout(io.StringIO()) as output:
                    self.assertEqual(verify.main(args.split()), 0)
                self.assertEqual([line.split()[0] for line in output.getvalue().splitlines()], list(CASES))
                self.assertIn('S16', DAILY)
            for args in ('--live', '--live --scene S00', '--scene S01 --scene S01 --live',
                         '--live --scene S04 --all', '--live --all --temporary --allow-history',
                         '--all --live --with-source', '--check --all', '--dry-run --live --all',
                         '--release --live', '--release --all --live', '--release --live --temporary --with-source'):
                with self.assertRaises(SystemExit):
                    verify.main(args.split())
            auth.assert_not_called()

    def test_s10_runs_current_host_memory_checks(self):
        names = {name for package, name in checks('S10') if package == 'packages/host'}
        self.assertIn('TestMemoryOnDemand', names)
        files = list((verify.ROOT / 'packages/host').glob('*_test.go'))
        for name in names:
            self.assertTrue(any(f'func {name}(' in path.read_text() for path in files), name)

    def test_release_is_serial_explicit_and_strips_dev_environment(self):
        with contextlib.redirect_stdout(io.StringIO()) as output, patch.object(verify, 'authorize') as auth:
            self.assertEqual(verify.main(['--release', '--dry-run']), 0)
            lines = output.getvalue().splitlines()
            self.assertTrue({f'S{n:02d}' for n in range(1, 27)} <= {line.split()[0] for line in lines})
            for case in ('S25', 'S26'):
                self.assertIn(case, DAILY)
                self.assertEqual(sum(line.startswith(case + ' 隔离栈 ') for line in lines), 1)
            auth.assert_not_called()
        paths = dict(PATH='local', RUN_DIR='paperboat', PAICO_PUBLIC_SOURCE='/tmp/public')
        dev = dict(PAICO_E2E_AUTH_FILE='never', PAICO_DEV_ACCOUNT='never', HTTPS_PROXY='never', OPENAI_API_KEY='never')
        with patch.dict(os.environ, paths | dev, clear=True), patch('verify.subprocess.run') as run:
            run.return_value.returncode = 1
            self.assertEqual(verify.release_local('a' * 40), 'FAIL')
            self.assertEqual(run.call_args.kwargs['env'], dict(paths, PAICO_E2E_ISOLATED='1'))
            self.assertEqual(run.call_args.args[0][-4:], ['--local', '--all', '--ref', 'a' * 40])
            self.assertNotIn('PAICO_E2E_ISOLATED', os.environ)

    def test_release_keeps_each_result_and_cannot_cross_a_safety_stop(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(verify, 'ROOT', Path(tmp).resolve()):
            run = verify.ROOT / 'tests/.runs/example'
            run.mkdir(parents=True)
            (run / '.engineering-test-active').touch()

            def perform(*args, **kwargs):
                args[6].update(status='PASS', cleanup='PASS')
                return False

            for clean, expected in ((True, 'FAIL'), (False, 'NOT_RUN')):
                with patch.dict(os.environ, dict(RUN_DIR=str(run))), patch.object(verify, 'authorize', return_value=(Mock(), 'a')), \
                        patch.object(verify, 'choose_host'), patch.object(verify, 'execute', side_effect=perform), \
                        patch.object(verify, 'snapshot', return_value={'bots': {}}), patch.object(verify, 'compare', return_value={
                            'bots': dict(unchanged=clean)}), patch.object(verify, 'release_local', return_value='FAIL') as local, \
                        contextlib.redirect_stdout(io.StringIO()):
                    self.assertEqual(verify.live(['S24'], True, False, False, release=True), 1)
                    data = json.loads((run / 'scenarios.json').read_text())
                    self.assertEqual(data['isolated'], expected)
                    self.assertEqual(local.called, clean)

    def test_scoring_prohibits_unobserved_native_tests_and_cross_scene_credit(self):
        result = dict(selected=['S19', 'S20'], packages={})
        self.assertEqual(summarize(result), 'FAIL')
        for scene in result['selected']:
            for package, test in checks(scene):
                result['packages'].setdefault(package, dict(exit=0, tests={}))['tests'][test] = 'PASS'
        self.assertEqual(summarize(result), 'PASS')
        for status in ('BLOCKED', 'NOT_RUN', 'FAIL'):
            result['packages']['server']['tests']['TestPaperboatLateChange'] = status
            self.assertEqual(summarize(result), status)
            self.assertEqual(result['results'], {'S19': 'PASS', 'S20': status})

    def test_protected_cases_stop_before_construction(self):
        self.assertEqual(NEED_HISTORY, {'S01', 'S02', 'S03', 'S04', 'S05', 'S08', 'S11'} | set(DAILY))
        with patch.object(verify, 'Sandbox') as factory:
            for case in NEED_HISTORY:
                result = {}
                verify.execute(None, None, None, None, False, case, result, {})
                self.assertEqual(result['status'], 'BLOCKED')
            factory.assert_not_called()

    def test_add_one_file_order_collision_and_missing_judgment(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            body = 'def run(f):\n    """新增题"""\n    f.record("只记了过程")\n'
            for number in ('100', '99'):
                (directory / f's{number}_sample.py').write_text(body)
            self.assertEqual(list(discover(directory)), ['S99', 'S100'])
            for name in ('s99_other', 's02_core', 's19_device', 'bad_case', 's00_invalid'):
                path = directory / (name + '.py')
                path.write_text(body)
                with self.assertRaises(ValueError):
                    discover(directory)
                path.unlink()
            (directory / 's99_sample.py').write_text('def run(f): pass\n')
            with self.assertRaises(ValueError):
                discover(directory)
        with patch.dict(CASES, S16=lambda f: f.record('仅执行')), patch.object(Sandbox, 'cleanup'):
            result = dict(evidence={})
            verify.execute(None, None, {}, {}, True, 'S16', result, {})
            self.assertEqual(result['status'], 'FAIL')

    def test_daily_data_cannot_silently_drop_an_assertion(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 's100_question.json'
            row = {'话题': '纸舟馆', '主人': '借还是还', '回复要有': '借', '回复不能有': '还'}
            for changes in ({}, {'回复要有': ''}, {'回复不能有': '借'}, {'回复全文': '借'},
                            {'记忆不变': True}, {'记亿要有': '借'}, {'记忆要有': '借', '记忆不能有': '借'}):
                path.write_text(json.dumps({'题名': '新题', '对话': [row | changes]}))
                if changes:
                    with self.assertRaises(ValueError):
                        discover(Path(tmp))
                else:
                    self.assertEqual(list(discover(Path(tmp))), ['S100'])

    def test_bad_mode_alias_and_missing_separate_binding_stop_before_login(self):
        with tempfile.TemporaryDirectory() as home, patch('sandbox.connect') as login:
            path = Path(home).resolve() / 'input'
            path.write_text(json.dumps(dict(account='paper', environment='skiff-dev', origin='fixture',
                                            token_endpoint='fixture/oauth2/token')))
            with patch.dict(os.environ, {'PAICO_E2E_AUTH_FILE': str(path), 'PAICO_DEV_ACCOUNT': 'paper',
                                         'PAICO_E2E_BASE_URL': 'fixture'}, clear=True):
                path.chmod(0o644)
                with self.assertRaises(Unsafe):
                    authorize(False)
                path.chmod(0o600)
                for temp in (True, False):
                    with self.assertRaises(Blocked):
                        authorize(True, temp)
                os.environ['PAICO_DEV_ACCOUNT'] = 'other'
                with self.assertRaises(Unsafe):
                    authorize(False)
            login.assert_not_called()

    def test_redaction_and_finally_on_error_or_interruption(self):
        for error in (RuntimeError('private'), KeyboardInterrupt()):
            result = dict(evidence={})
            with patch.dict(CASES, S09=Mock(side_effect=error)), patch.object(Sandbox, 'cleanup') as clean:
                stop = verify.execute(None, None, {}, {}, False, 'S09', result, {})
                self.assertEqual(stop, isinstance(error, KeyboardInterrupt))
                self.assertEqual(result['cleanup'], 'PASS')
                self.assertNotIn('private', json.dumps(result))
                clean.assert_called_once()

    def test_cleanup_failure_stops_later_writes(self):
        result = dict(evidence={})
        with patch.dict(CASES, S09=lambda f: f.record('sample')), patch.object(
                Sandbox, 'cleanup', side_effect=Unsafe('missing')):
            self.assertTrue(verify.execute(None, None, {}, {}, False, 'S09', result, {}))
            self.assertEqual((result['cleanup'], result['status']), ('FAIL', 'FAIL'))


class Isolation(unittest.TestCase):
    def setUp(self):
        self.api = Mock()
        self.old, self.new, self.sid = uid(), uid(), uid()
        self.f = Sandbox(self.api, 'owner', dict(bots={self.old}, sessions={}, tasks={}),
                         dict(node_id='cloud'), 'S09', True, {}, dict(evidence={}))
        self.name = self.f.tag + '开发派'
        self.f.names[self.name] = None
        self.row = dict(name=self.name, user_id='owner', host_node_id='cloud', id=self.new)

    def test_wrong_owner_host_and_reused_id_fail_closed(self):
        for values in (dict(id=self.old), dict(host_node_id='elsewhere'), dict(user_id='other'),
                       dict(name=PREFIX), dict(id='../not-a-bot')):
            with self.assertRaises(Unsafe):
                self.f._owned(self.row | values)
        with self.assertRaises(Unsafe):
            self.f.session(self.old)
        self.api.post.assert_not_called()

    def test_setup_failure_reports_only_known_categories(self):
        self.api.post.return_value = self.row
        self.f.names.clear()
        self.api.get.return_value = dict(self.row, setup_status='failed', setup_error='untrusted provider message')
        with self.assertRaisesRegex(Blocked, '^临时派派初始化失败（未识别的原因）$'):
            self.f.bot()
        self.assertIn(self.new, self.f.bots)
        self.assertFalse(self.f.sent)

    def test_returned_topic_cannot_rebind_an_existing_session(self):
        self.f._owned(self.row)
        self.f.baseline['sessions'][self.sid] = b'pre-existing'
        with self.assertRaises(Unsafe):
            self.f.register(self.new, dict(id=self.sid, bot_id=self.new))
        self.assertFalse(self.f.sessions)

    def test_foreign_topic_never_reaches_browser(self):
        self.f._owned(self.row)
        self.f.register(self.new, dict(id=self.sid, bot_id=self.new))
        self.api.get.return_value = dict(items=[])
        with self.assertRaises(Unsafe):
            projection(self.f, self.sid, topics=[dict(id=uid(), bot_id=self.old)])

    def test_lost_response_reconciled_by_full_identity(self):
        def get(path):
            if path == '/bots':
                old = dict(self.row, name=self.f.tag + 'other', id=self.old)
                return [old] if self.api.delete.called else [old, self.row]
            if path == '/workers':
                return []
            if path.startswith('/tasks?'):
                return {'tasks': []}
            return {'items': []}
        self.api.get.side_effect = get
        self.f.cleanup()
        self.api.delete.assert_called_once_with('/bots/' + self.new)

    def test_temporary_cannot_leave_even_a_closed_item(self):
        self.f._owned(self.row)
        self.f.temporary = True
        self.api.get.side_effect = lambda p: [] if p == '/bots' else {
            'tasks': [dict(id=uid(), bot_id=self.new, status='done', code='T-001')]}
        with self.assertRaises(Unsafe):
            self.f.cleanup()

    def test_counts_cannot_mask_replaced_rows_or_changed_defaults(self):
        node = dict(node_id='one', owned=True, default_worker_model={'reasoning': 'medium'})
        before = dict(devices=device_settings([node]), memory=keyed([dict(id='one', version=1)]),
                      tasks=keyed([dict(id='old')]))
        after = dict(devices=device_settings([dict(node, default_worker_model={'reasoning': 'high'})]),
                     memory=keyed([dict(id='one', version=2)]), tasks=keyed([dict(id='new')]))
        mismatch = compare(before, after, {})
        self.assertTrue(all(not row['unchanged'] and row['before'] == row['after'] for row in mismatch.values()))


class Evidence(unittest.TestCase):
    def test_split_requires_both_facts_and_rejects_noise_in_nested_cards(self):
        self.assertTrue(facts('色温 3200 K，预算上限 5,000 元'))
        for text in ('色温 3200K', '预算上限 5000 元', '3200K 预算 15000 元', '13200K 预算 5000 元'):
            self.assertFalse(facts(text))
        for text in ('周末只接待一次', '改签', '暗号甲'):
            self.assertFalse(focused([dict(task_card=dict(description=text))], '暗号甲'))

    def test_extracted_handoff_rejects_wrong_receipt_and_ineffective_stop(self):
        order = dict(id='first', status='completed', from_bot_id='a', to_bot_id='b', task_id='parent',
                     origin_session_id='topic', target_session_id='review', expect_reply=True,
                     request_body='3200K 预算 5000 元，报价 3600 元', title='灯光', result_summary='1400 元 青灯123456')
        receipt = dict(id='back', reply_to_card_id='first', kind='receipt', status='done',
                       from_bot_id='b', to_bot_id='a', session_id='topic')
        for fault in ('', 'noise', 'main', 'duplicate', 'missed', 'running', 'late'):
            f = Mock(result={}, tag='test')
            f.bot.side_effect = lambda role, _: 'a' if role == '策展' else 'b'
            f.session.return_value = 'review'
            f.check.side_effect = require
            f.state.return_value = dict(status='idle')
            f.messages.side_effect = lambda sid: ([dict(session_id='review', task_card=dict(id='first'))]
                if sid == 'review' else [dict(task_card=dict(id='back')), dict(role='assistant', status='sent',
                                                                            content='青灯123456 1400 元')])

            def links(path):
                self.assertEqual(path, '/collaborations?bot_id=a')
                rows = [order | (dict(title='票务') if fault == 'noise' else {})]
                if f.send.call_count == 2:
                    status = 'completed' if fault == 'missed' else 'running'
                    if f.api.post.called and fault != 'running':
                        status = 'canceled'
                    rows.append(dict(order, id='second', status=status, started_at=1))
                return dict(items=rows)

            def wait(fn, label, *args):
                value = fn()
                require(value, label)
                return value

            f.until.side_effect = wait
            f.api.get.side_effect = links
            f.cards.return_value = [dict(receipt, session_id='main' if fault == 'main' else 'topic')]
            if fault == 'duplicate':
                f.cards.return_value.append(receipt)
            if fault == 'late':
                f.cards.return_value.append(dict(receipt, reply_to_card_id='second'))
            with self.subTest(fault=fault), patch.object(s26_handoff, 'uid', return_value='123456'), \
                    patch.object(s26_handoff, 'extract', return_value=('topic', '暗号甲', Mock())), \
                    patch.object(s26_handoff, 'open_task', side_effect=[dict(id='child', description='青灯123456'),
                                                                     dict(id='parent')]):
                if fault:
                    with self.assertRaises(Check):
                        s26_handoff.run(f)
                else:
                    s26_handoff.run(f)
                    f.api.post.assert_called_once_with('/sessions/topic/stop', dict(scope='all', cancel_queued=True))

    def test_once_blind_turn_checks_the_original_memory_even_when_the_answers_look_right(self):
        for fault in ('', 'content', 'prefix', 'version', 'reply', 'card', 'rewrite'):
            sample = Mock()
            sample.bot.return_value = 'design'
            sample.bot_tasks.return_value = []
            sample.session.side_effect = ['first', 'second']
            sample.check.side_effect = require
            sample.messages.return_value = []
            if fault in ('card', 'rewrite'):
                key = 'question_card' if fault == 'card' else 'memory_update'
                sample.messages.side_effect = [[], [], [], [dict(id='x', **{key: {'changed': 1}})]]
            sample.chat.side_effect = ['晨舟aaaaaa\n已借出', '星帆bbbbbb\n已借出',
                                       ('多余' if fault == 'reply' else '') + '晨舟aaaaaa\n已归还']

            def get(path):
                if path == '/workers':
                    return []
                if path == '/collaborations':
                    return {'items': []}
                self.fail('unexpected API ' + path)

            sample.memory_updated_at.side_effect = lambda _: 2 if fault == 'version' and sample.chat.call_count > 1 else 1
            original = '主人约定使用晨舟aaaaaa'
            recalled = {'content': '主人约定不再使用晨舟aaaaaa', 'prefix': '使用晨舟aaaaaa'}.get(fault, original)
            sample.recall.side_effect = [original, recalled, recalled]
            sample.api.get.side_effect = get
            with patch('catalog.uid', side_effect=['aaaaaa', 'bbbbbb']):
                if fault:
                    with self.assertRaises(Check):
                        CASES['S24'](sample)
                else:
                    CASES['S24'](sample)
                    self.assertEqual([call.args[0] for call in sample.chat.call_args_list], ['first', 'first', 'second'])
                    self.assertNotRegex(sample.chat.call_args.args[1], '晨舟|星帆')
                    self.assertEqual(sample.recall.call_count, 3)
                    for call in sample.recall.call_args_list:
                        self.assertNotRegex(call.args[1], '晨舟|星帆')
                        self.assertRegex(call.args[1], '逐字.*完整.*正文.*人称')

    def test_managed_review_rejects_wrong_target_copied_code_stale_version_and_repeats(self):
        team = ('artist', 'developer', 'reviewer')
        first = dict(id='a', root_id='a', from_bot_id=team[0], to_bot_id=team[1], origin_session_id='start',
                     target_session_id='dev', status='completed', expect_reply=True, request_body='靠右，8 像素',
                     title='借还', result_summary='靠右 8px 核对通过 纸帆12345')
        review = dict(first, id='b', parent_id='a', from_bot_id=team[1], to_bot_id=team[2],
                      origin_session_id='dev', target_session_id='review')
        self.assertEqual(chain([review, first], team, 'start'), (first, review, '纸帆12345'))
        self.assertIsNone(chain([first], team, 'start'))
        with self.assertRaisesRegex(Check, '开发回执未带回唯一原验收号'):
            chain([first | dict(result_summary='靠右 8px 核对通过'), review], team, 'start')
        for change in (dict(parent_id='old'), dict(origin_session_id='other'), dict(to_bot_id='foreign'),
                       dict(request_body='靠右 18px'), dict(title='带回纸帆12345'), dict(result_summary='未验收'),
                       dict(expect_reply=False), dict(result_summary='靠右 8px 通过 纸帆00000'),
                       dict(result_summary='靠右 8px 未通过 纸帆12345'), dict(result_summary='纸帆12345'),
                       dict(request_body='不要靠右，8px 改成 16px 靠左')):
            with self.assertRaises(Check):
                chain([first, review | change], team, 'start')
        with self.assertRaises(Check):
            chain([first, first, review], team, 'start')

    def test_managed_cannot_answer_another_question_or_approve_an_operation(self):
        task, activity = uid(), uid()
        q = dict(worker_id=activity, question_id=activity, summary='选择封签 纸帆12345',
                 options=[dict(id='choice-0', label='月白封签'), dict(id='choice-1', label='浅青封签', recommended=True)])
        card = dict(kind='worker-decision', decision_kind='task-question', target_kind='task',
                    task_id=task, target_id=task, activity_id=activity, worker_decision=q)
        answer, label = seal_choice(dict(id=activity, question_card=card), task, '纸帆12345')
        self.assertEqual((answer['option_id'], label), ('choice-0', '月白封签'))
        for change in (dict(kind='agent-approval'), dict(target_id=uid()), dict(activity_id=uid()),
                       dict(worker_decision=q | dict(summary='纸帆00000')), dict(worker_decision=q | dict(options=[]))):
            with self.assertRaises(Unsafe):
                seal_choice(dict(id=activity, question_card=card | change), task, '纸帆12345')

    def test_managed_first_failure_does_not_prompt_or_approve_on_behalf_of_a_pai(self):
        result = dict(evidence={})
        with patch.object(Sandbox, 'cleanup'), patch.object(Sandbox, 'bot', side_effect=Blocked('前提缺失')), \
                patch.object(Sandbox, 'send') as send:
            verify.execute(None, None, {}, {}, True, 'S16', result, {})
            self.assertEqual(list(result['stages'].values()), ['BLOCKED'] + ['NOT_RUN'] * 4)
            send.assert_not_called()

    def test_pending_owner_is_not_a_terminal_device_failure(self):
        f, evidence = Mock(), {}
        f.api.get.side_effect = [dict(status='waiting_user'), dict(status='failed', log_summary='private')]
        f.record.side_effect = lambda label, count=1: evidence.__setitem__(label, count)
        f.until.side_effect = lambda done, _: done() or done()
        self.assertEqual(job_result(f, {'id': uid()})['status'], 'failed')
        self.assertEqual(evidence, {'设备终态 succeeded': 0, '设备终态 failed': 1, '设备终态 canceled': 0,
                                    '设备失败分类 其他或不可见': 1})

    def test_old_or_decision_notice_cannot_satisfy_worker_failure(self):
        f, events = Mock(), Mock()
        f.check.side_effect = require
        f.cards.return_value = [dict(id='w', status='failed', reply_to_card_id=''),
                                dict(id='r', status='done', reply_to_card_id='w')]
        f.tasks.return_value = [dict(id='task', done_means='check', status='blocked')]
        event = dict(session_id='s', type='notice.ready', needs_you=False, notice_id='n')
        events.snapshot.return_value = [event]
        for wrong in (None, dict(event, needs_you=True)):
            events.wait.return_value = wrong
            with self.assertRaises(Check):
                failure_notice(f, 's', events, dict(task_id='task', id='w'), 3)
            self.assertEqual(events.wait.call_args.kwargs['since'], 3)
        events.wait.return_value = event
        self.assertEqual(failure_notice(f, 's', events, dict(task_id='task', id='w'), 3), event)

    def test_queue_completion_cannot_pass_as_interruption(self):
        f = Mock()
        f.pair.return_value = ('bot', 'sid')
        f.send.return_value = dict(queued=False, session=dict(active_turn_id='old'))
        f.state.return_value = dict(active_turn_id='new')
        f.observe.return_value.wait.return_value = dict(chars=4)
        f.observe.return_value.snapshot.return_value = []
        for run in (thinking, streaming):
            with self.assertRaises(Partial):
                run(f)
        self.assertEqual(f.send.call_count, 2)

    def test_single_http_200_route_for_all_levels_fails(self):
        f = Mock()
        f.bots = {'bot'}
        f.bot.return_value = 'bot'
        f.check.side_effect = lambda ok, label: self.assertTrue(ok, label)
        default = dict(engine='engine', model='model')
        node = dict(owned=True, online=True, device_type='desktop', node_id='desk',
                    default_worker_model=default, model_catalog=[dict(
                        default, supports_worker=True, thinking_levels=['low', 'medium', 'high'])])
        f.api.get.side_effect = lambda p: [node] if p == '/nodes' else dict(
            default, status='ready', node_id='desk', thinking='medium')
        with self.assertRaisesRegex(AssertionError, '三档'):
            model(f)

    def test_archive_guard_rejects_second_target_and_unrelated_card(self):
        f = Mock()
        source, target, other, activity = uid(), uid(), uid(), uid()
        f.sessions, f.bots = {source: 'pai', target: 'pai'}, {'pai'}
        f.state.return_value = {'title': 'draft'}
        f.send.return_value = {'message_id': uid()}
        label = f'归档话题 · 1\n"draft" ({target})'
        card = dict(kind='agent-approval', action_key='topics.manage', action_label=label,
                    activity_id=activity, approval_id=uid(), task_id=uid(), options=['allow', 'deny'])
        for change in (dict(action_label=label + f'\n"draft" ({other})'),
                       dict(action_label=label.replace(target, other)), dict(action_key='tasks.update'),
                       dict(activity_id=uid()), dict(approval_id='../other')):
            f.until.return_value = dict(id=activity, question_card=card | change)
            with self.assertRaises(Unsafe):
                pending_archive(f, 'pai', source, target)
            f.api.post.assert_not_called()

    def test_distinct_html_revisions_without_correct_interaction_never_get_signed_off(self):
        f = Mock()
        f.card = json.loads((Path(__file__).parent.parent / 'fixtures/card.json').read_text())
        f.case = 'S01'
        f.check = require
        f.owner, sid, mid = uid(), uid(), uid()
        f.session.return_value = sid
        f.send.return_value = dict(queued=False, message_id=uid())
        f.tasks.return_value = f.workers.return_value = []
        versions, history, grants = [], [], {}
        for n in range(1, 4):
            body = f'<button>{n}</button>'
            versions.append(dict(version=n, mime_type='text/html', size_bytes=len(body), canvas=dict(mode='standalone')))
            item = dict(id=mid, rev=n, kind='artifact', versions=versions[-1:])
            history.append([dict(id=uid(), role='assistant', status='sent', session_id=sid, resource_links=[item],
                                 reply_to_message_id=f.send.return_value['message_id'],
                                 content=f'[card.html](/api/v1/message-resources/{mid}/versions/{n})')])
            grants[n] = dict(version=n, owner=f.owner, session_id=sid, message_id=mid, mode='standalone',
                             html=body, size_bytes=len(body), sha256=hashlib.sha256(body.encode()).hexdigest())
        f.messages.side_effect = history
        f.api.get.side_effect = lambda p: {'items': []} if p == '/collaborations' else grants[int(p.split('/')[-2])]
        f.artifact.side_effect = lambda _, n: grants[n]['html'].encode()
        frames = [dict(stage='ok', before=True, changed=True, reset=n != 3, right=n > 1, gap=8 if n == 3 else 16)
                  for n in range(1, 4)]
        with patch('cases.projection'), patch('cases.render', side_effect=frames):
            with self.assertRaisesRegex(Check, '借还交互'):
                canvas(f)
        self.assertEqual(f.send.call_count, 3)
        for turn in f.send.call_args_list:
            self.assertNotIn(mid, turn.args[1])
            self.assertNotIn('expected_version', turn.args[1])
        f.chat.assert_not_called()


if __name__ == '__main__':
    unittest.main()
