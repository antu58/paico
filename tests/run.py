#!/usr/bin/env python3
"""Allocate a private evidence directory; delegate assertions to the selected test."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

TESTS = Path(__file__).resolve().parent
ROOT = TESTS.parent


def records(*args):
    skill = Path(os.getenv('SKILL_DIR', ''))
    script = skill / 'scripts/runs.py'
    if not skill.is_absolute() or not script.is_file():
        sys.exit('BLOCKED：请将 SKILL_DIR 指向已安装的 engineering-test v2，见 tests/shared/environment.md。')
    result = subprocess.run([sys.executable, '-B', script, *args], stdout=subprocess.PIPE, text=True)
    if result.returncode:
        sys.exit(result.returncode)
    return result.stdout.strip()


def entry(target):
    # Published commands use layer/domain/file; no filesystem aliases or fallback discovery.
    parts = target.removeprefix('tests/').split('/')
    if len(parts) != 3 or not all(parts) or '..' in parts:
        sys.exit('请选择 tests/index.md 中的测试入口')
    module, layer, name = parts
    if module in ('ui', 'api', 'e2e', 'security'):
        module, layer = layer, module
        if layer == 'security':
            layer = 'api' if module == 'gateway' else 'e2e'
        if layer == 'e2e' and name == 'verify.py' and module in ('events', 'upgrade'):
            name = f'verify_{module}.py'
        module = {'account': 'auth', 'keychain': 'auth', 'settings': 'auth',
                  'quota': 'operations', 'gateway': 'operations', 'upgrade': 'operations',
                  'branding': 'workspace', 'events': 'workspace', 'notifications': 'workspace',
                  'members': 'workspace', 'skills': 'extensions', 'mcp': 'extensions'}.get(module, module)
    if (not module.isidentifier() or layer not in ('api', 'ui', 'e2e', 'evals')
            or not (name.startswith('verify') or 'audit.' in name
                    or name.endswith(('-audit.cjs', '_eval.py')))):
        sys.exit('请选择 tests/index.md 中的测试入口')
    return f'{module}/{layer}/{name}'


def main():
    if not __debug__:
        sys.exit('BLOCKED：Python 优化模式会跳过测试断言')
    os.chdir(ROOT)
    if len(sys.argv) == 1:
        sys.exit('用法：python3 tests/run.py api --list | api-read --case P-1 | <业务/技术层/脚本> [参数] | --start')
    target, *args = sys.argv[1:]
    if target == '--start':
        if 'RUN_DIR' in os.environ:
            sys.exit('请复用已导出的 RUN_DIR，不要重复分配')
        print(records('start'))
        return 0
    api = target in ('api', 'api-read')
    if target == 'api-read':
        args.insert(0, '--dev-read')
    if api and ('--list' in args or '--dry-run' in args):
        sys.dont_write_bytecode = True
        from shared import api_runner as runner
        return runner.main(args)
    if not api:
        target = entry(target)
    script = TESTS / ('shared/api_runner.py' if api else target)
    if not script.is_file() or script.resolve() != script:
        sys.exit('请选择 tests/index.md 中的测试入口')
    scene = target in ('extensions/ui/mcp-browser.audit.cjs', 'chat/ui/session-switch-browser.audit.cjs')
    action = target in ('chat/ui/message-resource.audit.cjs', 'chat/ui/reply.audit.cjs', 'chat/ui/repeat-copy.audit.cjs')
    if script.suffix in ('.js', '.cjs') and (script.parent.name == 'ui' or script.name.startswith('keychain-')):
        if not scene:
            flags = {'chat-queue-browser.audit.cjs': ('running', 'resend', 'typing'),
                     'first-person-cards.audit.cjs': ('--actions',),
                     'keychain-mac.audit.cjs': ('--rebuild',),
                     'keychain-bundle-id-mac.audit.cjs': ('--observe-only',),
                     'desktop-installs.audit.cjs': ('--agent-menu',),
                     'member-skills-browser.audit.cjs': ('info',),
                     'soft-avatars-browser.audit.cjs': ('--with-download-preview',),
                     'sidebar-b2-scenes-browser.audit.cjs': ('--with-download-preview',)}.get(script.name, ())
            if (args and not action and (len(args) != 1 or args[0] not in flags)) or 'SKIFF_QA_TARGET' in os.environ:
                sys.exit('该脚本不支持此选择器，不回退全量')
        if 'SKIFF_QA_CASE' in os.environ and (
                script.name == 'update-reset.audit.cjs' or '../../shared/browser.cjs' not in script.read_text()):
            sys.exit('该脚本不支持 SKIFF_QA_CASE')
        if 'SKIFF_QA_SURFACE' in os.environ and script.name not in (
                'running-bookmark-browser.audit.cjs', 'chat-queue-browser.audit.cjs', 'soft-avatars-browser.audit.cjs'):
            sys.exit('该脚本不支持 SKIFF_QA_SURFACE')
        if 'SKIFF_QA_MATRIX' in os.environ and script.name != 'global-search-browser.audit.cjs':
            sys.exit('该脚本不支持 SKIFF_QA_MATRIX')
    if 'RUN_DIR' in os.environ:
        parent = Path(os.environ['RUN_DIR'])
        if parent.parent != TESTS / '.runs' or f'active {parent.relative_to(ROOT)}' not in records('list').splitlines():
            sys.exit('BLOCKED：RUN_DIR 必须是本仓库的活动记录')
        return execute(Path(tempfile.mkdtemp(dir=parent, prefix='run-')), target, args, script, api, scene, action)

    run = Path(records('start'))
    try:
        return execute(run, target, args, script, api, scene, action)
    finally:
        records('finish', run.name)


def execute(run, target, args, script, api, scene, action):
    print(f'RUN_DIR={run}', file=sys.stderr, flush=True)
    report = run / 'result.txt'
    report.write_text(f'{target}\n未完成\n')
    env = dict(os.environ, RUN_DIR=str(run), SKIFF_QA_DIR=str(run / 'screenshots'),
               PYTHONPATH=str(TESTS), PYTHONDONTWRITEBYTECODE='1')
    (run / 'screenshots').mkdir()
    if script.suffix == '.py':
        command = [sys.executable, '-B', str(script)]
        if not api and script.name.startswith('verify') and script.name != 'verify-icon-pack.py':
            env['PYTHONPATH'] += os.pathsep + str(ROOT / 'deploy/local')
    else:
        command = ['node']
        if script.suffix == '.js':
            command.append(str(TESTS / 'shared/browser.cjs'))
        command.append(str(script))
    missing = []
    local = (script.name.startswith('verify_') and script.name not in ('verify_events.py', 'verify_upgrade.py', 'verify_reset_cards_browser.cjs', 'verify_decoupled_layout.cjs')) or (
        target == 'workspace/e2e/verify.py' and args != ['--event-contract'])
    if local and script.suffix == '.py':
        config = ROOT / 'deploy/local'
        if script.name == 'verify_sessions.py':
            config = Path(env.get('SKIFF_LOCAL_CONFIG_DIR', config))
        if not Path(env.get('SKIFF_LOCAL_ENV_FILE', config / '.env')).is_file():
            missing.append('准备独立本机 Compose 配置或设置 SKIFF_LOCAL_ENV_FILE')
    if (local or script.name.startswith('keychain-') or target == 'operations/e2e/verify_upgrade.py') and env.get('PAICO_E2E_ISOLATED') != '1':
        missing.append('确认隔离栈、专用账号与写入权限后设置 PAICO_E2E_ISOLATED=1')
    if (script.suffix == '.js' or script.name == 'member-skills-browser.audit.cjs') and not env.get('SKIFF_QA_URL'):
        missing.append('配置本机预览 SKIFF_QA_URL')
    if not shutil.which(command[0]):
        missing.append('安装 ' + command[0])
    elif script.suffix in ('.js', '.cjs'):
        module = 'playwright-core' if 'playwright-core' in script.read_text() else 'playwright'
        if subprocess.call(['node', '-e', 'require.resolve(process.argv[1])', module], env=env,
                           cwd=script.parent, stderr=subprocess.DEVNULL):
            missing.append('通过 NODE_PATH 提供 ' + module)
    if missing:
        reason = 'BLOCKED：' + target + '；请' + '、'.join(missing) + '，见 TESTING.md。'
        report.write_text(f'{target}\n{reason}\n')
        sys.exit(reason)
    if api:
        # Only this harness guarantees redacted output. Never archive arbitrary logs or argv.
        with (run / 'api.md').open('wb') as out, subprocess.Popen(
                command + args, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as result:
            for line in result.stdout:
                out.write(line)
                out.flush()
                sys.stdout.buffer.write(line)
                sys.stdout.buffer.flush()
    elif script.parent.name == 'ui' and script.suffix in ('.js', '.cjs'):
        # Electron can recreate session caches after application quit. Scope them to this child.
        with tempfile.TemporaryDirectory(prefix='pai-ui-') as tmp:
            result = subprocess.run(command + args, env=dict(env, TMPDIR=tmp, TMP=tmp, TEMP=tmp))
    else:
        result = subprocess.run(command + args, env=env)
    if result.returncode == 0 and action and not any((run / 'screenshots').glob('*/*.png')):
        report.write_text(f'{target}\nFAIL: missing action screenshots\n')
        sys.exit('目标动作未产生截图')
    if result.returncode == 0 and scene and args != ['--all'] and len(list((run / 'screenshots').glob('*.png'))) != 1:
        report.write_text(f'{target}\nFAIL: expected one screenshot\n')
        sys.exit('目标场景未产生唯一截图')
    report.write_text(f'{target}\nexit={result.returncode}\n')
    return result.returncode


if __name__ == '__main__':
    sys.exit(main())
