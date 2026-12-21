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


def start():
    runs = TESTS / '.runs'
    ignore = ROOT / '.gitignore'
    if (runs.is_symlink() or runs.is_mount() or (runs / '.git').exists() or ignore.is_symlink()
            or '/tests/.runs/' not in ignore.read_text().splitlines()
            or subprocess.call(['git', 'check-ignore', '-q', 'tests/.runs/probe']) != 0
            or subprocess.check_output(['git', 'ls-files', '--', 'tests/.runs/'])):
        sys.exit('BLOCKED：请检查 /tests/.runs/ 忽略规则、路径和已跟踪项，未写入记录。')
    runs.mkdir(exist_ok=True)
    parent = Path(os.environ.get('RUN_DIR') or runs).absolute()
    if parent != runs and (parent.parent != runs or parent.resolve() != parent
                           or not (parent / '.engineering-test-active').is_file()):
        sys.exit('BLOCKED：RUN_DIR 必须是本仓库中由 engineering-test 启动的活动目录。')
    return Path(tempfile.mkdtemp(dir=parent, prefix='run-'))


def main():
    os.chdir(ROOT)
    if len(sys.argv) == 1:
        sys.exit('用法：python3 tests/run.py api --list | api-read --case P-1 | <模式/业务/脚本> [参数] | --start')
    target, *args = sys.argv[1:]
    if target == '--start':
        print(start())
        return 0
    api = target in ('api', 'api-read')
    if target == 'api-read':
        args.insert(0, '--dev-read')
    script = TESTS / ('api/runner.py' if api else target)
    parts = Path(target).parts
    valid = (len(parts) == 3 and parts[0] in ('api', 'ui', 'e2e', 'security')
             and '/'.join(parts) == target and (script.name.startswith('verify')
             or 'audit.' in script.name or script.name == 'beta-lifeline-smoke.mjs'))
    if not (api or valid) or not script.is_file() or script.resolve() != script:
        sys.exit('请选择 TESTING.md 中的测试入口')
    scene = target in ('ui/mcp/mcp-browser.audit.cjs', 'ui/chat/session-switch-browser.audit.cjs')
    action = target in ('ui/chat/message-resource.audit.cjs', 'ui/chat/reply.audit.cjs', 'ui/chat/repeat-copy.audit.cjs')
    if parts[0] == 'ui' and script.suffix in ('.js', '.cjs'):
        if not scene:
            flag = {'chat-queue-browser.audit.cjs': 'running',
                    'soft-avatars-browser.audit.cjs': '--with-download-preview',
                    'sidebar-b2-scenes-browser.audit.cjs': '--with-download-preview',
                    'desktop-window-audit.cjs': '--legacy-overlay'}.get(script.name)
            if (args and not action and args != [flag]) or 'SKIFF_QA_TARGET' in os.environ:
                sys.exit('该脚本不支持此选择器，不回退全量')
        if 'SKIFF_QA_CASE' in os.environ and script.name != 'empty-center-browser.audit.cjs':
            sys.exit('该脚本不支持 SKIFF_QA_CASE')
    run = start()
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
    local = script.name.startswith('verify_') or (
        target == 'e2e/workspace/verify.py' and args != ['--event-contract'])
    if local and script.suffix == '.py':
        config = ROOT / 'deploy/local'
        if script.name == 'verify_sessions.py':
            config = Path(env.get('SKIFF_LOCAL_CONFIG_DIR', config))
        if not Path(env.get('SKIFF_LOCAL_ENV_FILE', config / '.env')).is_file():
            missing.append('准备独立本机 Compose 配置或设置 SKIFF_LOCAL_ENV_FILE')
    if (local or target.startswith('security/keychain/')) and env.get('PAICO_E2E_ISOLATED') != '1':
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
    else:
        result = subprocess.run(command + args, env=env)
    if result.returncode == 0 and action and not any((run / 'screenshots').glob('*/*.png')):
        report.write_text(f'{target}\nFAIL: missing action screenshots\n')
        sys.exit('目标动作未产生截图')
    if result.returncode == 0 and scene and args and len(list((run / 'screenshots').glob('*.png'))) != 1:
        report.write_text(f'{target}\nFAIL: expected one screenshot\n')
        sys.exit('目标场景未产生唯一截图')
    report.write_text(f'{target}\nexit={result.returncode}\n')
    return result.returncode


if __name__ == '__main__':
    sys.exit(main())
