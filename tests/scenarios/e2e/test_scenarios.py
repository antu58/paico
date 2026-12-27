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
from cases import CASES, NEED_HISTORY, canvas, failure_notice, job_result, model, pending_archive, streaming, thinking
from browser import projection
from sandbox import PREFIX, Sandbox, Unsafe, authorize, compare, device_settings, keyed
from shared.api_common import Blocked, Check, Partial, require, uid


class Selection(unittest.TestCase):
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
                self.assertEqual([line[:3] for line in output.getvalue().splitlines()],
                                 [f'S{i:02d}' for i in range(1, 16)])
            for args in ('--live', '--live --scene S00', '--scene S01 --scene S01 --live',
                         '--live --scene S04 --all', '--live --all --temporary --allow-history',
                         '--all --live --with-source', '--check --all', '--dry-run --live --all'):
                with self.assertRaises(SystemExit):
                    verify.main(args.split())
            auth.assert_not_called()

    def test_protected_cases_stop_before_construction(self):
        self.assertEqual(NEED_HISTORY, {'S01', 'S02', 'S03', 'S04', 'S05', 'S08', 'S11'})
        with patch.object(verify, 'Sandbox') as factory:
            for case in NEED_HISTORY:
                result = {}
                verify.execute(None, None, None, None, False, case, result, {})
                self.assertEqual(result['status'], 'BLOCKED')
            factory.assert_not_called()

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
        f.sessions = {source: 'pai', target: 'pai'}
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
        f.check = require
        f.owner, sid, mid = uid(), uid(), uid()
        f.session.return_value = sid
        f.send.return_value = dict(queued=False, message_id=uid())
        f.tasks.return_value = f.workers.return_value = []
        versions, history, grants = [], [], {}
        for n in range(1, 4):
            body = f'<button>{n}</button>'
            versions.append(dict(version=n, mime_type='text/html', size_bytes=len(body), canvas=dict(mode='standalone')))
            item = dict(id=mid, rev=n, kind='artifact', versions=versions.copy())
            history.append([dict(id=mid, role='assistant', session_id=sid, resource_card=item)])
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
