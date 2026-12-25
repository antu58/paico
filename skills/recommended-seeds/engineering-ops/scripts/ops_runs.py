"""在 Git 项目根执行；隔离本地运维配置，只清理本工具创建的单次记录。"""

import argparse
from datetime import datetime, timezone
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
from uuid import uuid4

ROOT = Path("ops/.runs")
LOCAL = Path(".ops.local")
MANIFEST = LOCAL / "README.md"
IGNORE = Path(".gitignore")
RULES = (b"/ops/.runs/", b"/.ops.local/")
ID = re.compile(r"[0-9]{8}T[0-9]{6}Z-[0-9a-f]{32}")
ACTIVE = ".engineering-ops-active"
DONE = ".engineering-ops-finished"
TEMPLATE = """# 本地运维清单

仅登记本地映射与受控引用，不写凭据值。按来源同步与轮换，私有文件权限设为 0600。

| 文件名 | 环境与用途 | 信息来源（统一归档或密码库条目） | 同步与轮换方式 |
| --- | --- | --- | --- |
| <相对文件名> | <环境与角色> | <来源引用> | <核对与更新入口> |
"""


def git(*args):
    return subprocess.run(["git", *args], stdout=subprocess.PIPE, check=True).stdout


def check_directory(path):
    if (path.is_symlink() or path.resolve() != path.absolute() or os.path.ismount(path)
            or (path.exists() and not path.is_dir()) or os.path.lexists(path / ".git")):
        raise ValueError(f"非普通项目目录：{path}")


def regular(path):
    info = path.lstat()
    return stat.S_ISREG(info.st_mode) and info.st_nlink == 1


def check_rule(rule):
    # 核对实际命中的来源与规则，避免宽泛忽略或反向规则掩盖配置错误。
    try:
        match = git("check-ignore", "--no-index", "-v", "--", rule[1:].decode())
    except subprocess.CalledProcessError:
        match = b""
    if not re.fullmatch(rb"\.gitignore:[0-9]+:" + re.escape(rule), match.partition(b"\t")[0]):
        raise ValueError(f"{rule.decode()} 精确忽略失效，请检查冲突规则")


def check_local():
    info = LOCAL.stat()
    if stat.S_IMODE(info.st_mode) != 0o700 or (hasattr(os, "getuid") and info.st_uid != os.getuid()):
        raise ValueError("请确认 .ops.local 属于当前用户且权限为 0700")
    if os.path.lexists(MANIFEST) and not regular(MANIFEST):
        raise ValueError("本地清单不是独立普通文件")


def verify(init=False, *, require_local=True):
    """离线校验允许干净检出不建私有目录；实际运行必须先初始化。"""
    root = os.fsdecode(git("rev-parse", "--show-toplevel").rstrip(b"\n"))
    if not Path(root).samefile(Path.cwd()):
        raise ValueError("请从 Git 项目根执行")
    for path in (ROOT.parent, ROOT, LOCAL):
        check_directory(path)
    for path in (ROOT, LOCAL):
        # 大小写不敏感的文件系统上，索引中可能登记了同一路径的不同拼写。
        if git("--icase-pathspecs", "ls-files", "-z", "--", path.as_posix()):
            raise ValueError(f"{path} 已有 Git 跟踪项；请人工审查，未修改索引")
    if LOCAL.exists():
        check_local()
    elif not init and require_local:
        raise ValueError("缺少 .ops.local；请先授权执行 init")
    if os.path.lexists(IGNORE) and not regular(IGNORE):
        raise ValueError("根 .gitignore 不是独立普通文件")
    try:
        git("check-ignore", "--no-index", "--", "OPS.md", "ops/index.md")
    except subprocess.CalledProcessError as error:
        if error.returncode != 1:
            raise
    else:
        raise ValueError("OPS.md 或 ops/index.md 被忽略；请勿忽略公共入口或整个 ops/")
    data = IGNORE.read_bytes() if IGNORE.exists() else b""
    missing = [rule for rule in RULES if rule not in data.splitlines()]
    if missing:
        if not init:
            raise ValueError(f"根 .gitignore 缺少 {missing[0].decode()}；请先授权执行 init")
        for rule in RULES:
            if rule not in missing:
                check_rule(rule)
        newline = b"\r\n" if b"\r\n" in data else b"\n"
        separator = newline if data and not data.endswith(b"\n") else b""
        with IGNORE.open("ab") as file:
            file.write(separator + newline.join(missing) + newline)
    for rule in RULES:
        check_rule(rule)


def local_status(init):
    if init:
        LOCAL.mkdir(mode=0o700, exist_ok=True)
        check_local()
        if not os.path.lexists(MANIFEST):
            fd = os.open(MANIFEST, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            with os.fdopen(fd, "w", encoding="utf-8") as file:
                file.write(TEMPLATE)
    if not any(LOCAL.iterdir()):
        status = "目录为空，请核对配置来源"
    elif not any(path != MANIFEST for path in LOCAL.iterdir()):
        status = "仅有清单，请核对配置来源"
    else:
        status = "目录非空，未验证凭据可用性"
    print(f"已验证 /ops/.runs/ 与 /.ops.local/ 的忽略规则及零跟踪；.ops.local 0700，{status}")


def state(path):
    check_directory(path)
    active, done = path / ACTIVE, path / DONE
    if os.path.lexists(active) and not os.path.lexists(done) and regular(active):
        return "active"
    if os.path.lexists(done) and not os.path.lexists(active) and regular(done):
        return "finished"
    return "unknown"


def remove_run(path):
    def fail(error):
        raise error

    for directory, _, _ in os.walk(path, onerror=fail):
        check_directory(Path(directory))
    shutil.rmtree(path)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    for name in ("init", "check", "start", "list", "finish", "clean"):
        command = commands.add_parser(name, allow_abbrev=False)
        if name in ("finish", "clean"):
            command.add_argument("id")
        if name == "clean":
            command.add_argument("--yes", action="store_true", help="确认删除此已结束的运行目录")
    args = parser.parse_args()
    verify(args.action == "init")
    if args.action in ("init", "check"):
        local_status(args.action == "init")
    elif args.action == "start":
        stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
        path = ROOT / f"{stamp}-{uuid4().hex}"
        path.mkdir(mode=0o700, parents=True, exist_ok=False)
        (path / ACTIVE).touch(exist_ok=False)
        print(path.absolute())
    elif args.action == "list":
        if not ROOT.exists():
            return
        for path in sorted(ROOT.iterdir()):
            if ID.fullmatch(path.name):
                print(state(path), path)
    else:
        if not ID.fullmatch(args.id):
            raise ValueError("只接受单个完整运行 ID")
        path = ROOT / args.id
        status = state(path)
        if args.action == "finish" and status == "active":
            (path / ACTIVE).rename(path / DONE)
        elif args.action == "clean" and status == "finished":
            if args.yes:
                remove_run(path)
                print("已清理", path)
            else:
                print("仅预览：将删除此目录及其内容", path.absolute())
        else:
            raise ValueError(f"拒绝 {args.action}：{path} 状态为 {status}")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as error:
        sys.exit(f"警告：{error}；请停止操作，勿向其他目录写入配置或记录。")
