"""在 Git 项目根执行；只管理本工具创建的单次测试记录。"""

import argparse
from datetime import datetime, timezone
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
from uuid import uuid4

TESTS = Path("tests")
ROOT = TESTS / ".runs"
IGNORE = Path(".gitignore")
RULES = (b"/tests/.runs/", b"tests/**/.local/")
ID = re.compile(r"[0-9]{8}T[0-9]{6}Z-[0-9a-f]{32}")
ACTIVE = ".engineering-test-active"
DONE = ".engineering-test-finished"


def git(*args):
    return subprocess.run(["git", *args], stdout=subprocess.PIPE, check=True).stdout


def check_directory(path):
    if (path.is_symlink() or path.resolve() != path.absolute() or os.path.ismount(path)
            or (path.exists() and not path.is_dir()) or (path / ".git").exists()):
        raise ValueError(f"非普通项目目录：{path}")


def public_tree(root):
    """只遍历项目测试树，不进入运行记录、私有资源、依赖和软链。"""
    pending = [root] if root.is_dir() else []
    while pending:
        parent = pending.pop()
        if (parent / ".git").exists():
            raise ValueError(f"不支持嵌套 Git 仓库：{parent}")
        files = []
        with os.scandir(parent) as children:
            for child in children:
                if child.name == ".local":
                    check_directory(parent / child.name)
                elif child.name in {".runs", ".git", "node_modules", ".venv", "__pycache__"} or child.is_symlink():
                    continue
                elif child.is_dir():
                    pending.append(parent / child.name)
                elif child.is_file():
                    files.append(child.name)
        yield parent, files


def check_ignored():
    # 未建目录也要验证；批量探测下级 .gitignore 的反向规则。
    probes = {b"tests/.runs/", b"tests/.local/", b"tests/__module__/.local/"}
    probes.update(os.fsencode(parent.as_posix() + "/.local/") for parent, _ in public_tree(TESTS))
    public = b"tests/index.md"
    result = subprocess.run(["git", "check-ignore", "--no-index", "-z", "--stdin"],
                            input=b"\0".join(probes | {public}) + b"\0", stdout=subprocess.PIPE)
    if result.returncode not in (0, 1):
        result.check_returncode()
    ignored = set(result.stdout.split(b"\0"))
    if public in ignored:
        raise ValueError("tests/index.md 被忽略；请勿忽略整个 tests/ 或测试索引")
    missing = probes - ignored
    if missing:
        raise ValueError(f"忽略失效：{os.fsdecode(min(missing))}；请检查冲突规则")


def verify(init=False):
    root = os.fsdecode(git("rev-parse", "--show-toplevel").rstrip(b"\n"))
    if not Path(root).samefile(Path.cwd()):
        raise ValueError("请从 Git 项目根执行")
    check_directory(ROOT.parent)
    check_directory(ROOT)
    if git("ls-files", "-z", "--", ROOT.as_posix(), ":(glob)tests/**/.local",
           ":(glob)tests/**/.local/**"):
        raise ValueError("tests/.runs/ 或 tests/**/.local/ 有 Git 跟踪项；请人工审查，未修改索引")
    if IGNORE.is_symlink() or (IGNORE.exists() and (
            not IGNORE.is_file() or IGNORE.stat().st_nlink != 1)):
        raise ValueError("根 .gitignore 不是独立普通文件")
    data = IGNORE.read_bytes() if IGNORE.exists() else b""
    missing = [rule for rule in RULES if rule not in data.splitlines()]
    if missing:
        if not init:
            raise ValueError(f"根 .gitignore 缺少 {b', '.join(missing).decode()}；请先授权执行 init")
        with IGNORE.open("ab") as file:
            newline = b"\r\n" if b"\r\n" in data else b"\n"
            separator = newline if data and not data.endswith(b"\n") else b""
            file.write(separator + newline.join(missing) + newline)
    check_ignored()


def state(path):
    check_directory(path)
    for marker, status in ((ACTIVE, "active"), (DONE, "finished")):
        flag = path / marker
        if flag.is_symlink():
            return "unknown"
        if flag.exists():
            return status if flag.is_file() else "unknown"
    return "unknown"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    for name in ("init", "verify", "start", "list", "finish", "clean"):
        command = commands.add_parser(name)
        if name in ("finish", "clean"):
            command.add_argument("id")
        if name == "clean":
            command.add_argument("--yes", action="store_true", help="确认删除此已结束的运行目录")
    args = parser.parse_args()
    verify(args.action == "init")
    if args.action in ("init", "verify"):
        print("已验证 /tests/.runs/ 和 tests/**/.local/")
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
                shutil.rmtree(path)
                print("已清理", path)
            else:
                print("仅预览：将删除此目录及其内容", path.absolute())
        else:
            raise ValueError(f"拒绝 {args.action}：{path} 状态为 {status}")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as error:
        sys.exit(f"警告：{error}；请停止操作，勿向其他目录写入记录。")
