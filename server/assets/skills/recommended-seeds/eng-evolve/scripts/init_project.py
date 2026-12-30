#!/usr/bin/env python3
"""补齐工程骨架，默认保留已有文件。"""

import argparse
from pathlib import Path
import sys


TEMPLATES = Path(__file__).resolve().parents[1] / "templates"
TEST_DIRS = ("tests/scenarios", "tests/guardrails", "tests/regressions")


def ensure_ignore(path):
    data = path.read_bytes() if path.exists() else b""
    for rule in reversed(data.decode("utf-8-sig").splitlines()):
        if rule.startswith("!"):
            break
        if rule.rstrip(" ") in (".local/", "/.local/"):
            return
    newline = b"\r\n" if b"\r\n" in data else b"\n"
    with path.open("ab") as stream:
        if data and not data.endswith(b"\n"):
            stream.write(newline)
        stream.write(b".local/" + newline)


def initialize(args):
    root = args.dir.expanduser().absolute()
    name = args.name if args.name is not None else root.name
    if not name.strip() or len(name.splitlines()) != 1 or name != name.strip():
        raise ValueError("请用 --name 指定单行项目名，去掉首尾空白。")
    files = ["AGENTS.md", "PREFERENCES.md", "Makefile", "scripts/check/check_eng_structure.py"]
    if args.with_map:
        files.append("MAP.md")
    if args.with_ops:
        files.append("OPS.md")

    # 写入前逐层检查，避免沿项目中的链接改到别处。
    dirs = (".", "tests", *TEST_DIRS, "scripts", "scripts/check", ".local")
    for rel in dirs:
        path = root / rel
        if path.is_symlink() or (path.exists() and not path.is_dir()):
            raise ValueError(f"{path} 需要是普通目录，请先核对路径。")
    for rel in [*files, ".gitignore"]:
        path = root / rel
        if path.is_symlink() or (path.exists() and (not path.is_file() or path.stat().st_nlink > 1)):
            raise ValueError(f"{path} 不是独立的普通文件，请先核对链接或文件类型。")

    for rel in dirs:
        (root / rel).mkdir(parents=True, exist_ok=True)
    for rel in TEST_DIRS:
        directory = root / rel
        if not any(directory.iterdir()):
            (directory / ".gitkeep").touch(exist_ok=False)
    ensure_ignore(root / ".gitignore")
    for rel in files:
        path = root / rel
        if path.exists() and not args.force:
            print(f"保留 {rel}")
            if rel == "Makefile" and not any(
                b"check_eng_structure.py" in line.partition(b"#")[0]
                for line in path.read_bytes().splitlines()
            ):
                print("迁移提示：请在现有 Makefile 的 check 目标中加入 "
                      "python3 scripts/check/check_eng_structure.py --dir .，并保留原测试命令。")
            continue
        source = (TEMPLATES / path.name).read_text(encoding="utf-8")
        with path.open("w" if args.force else "x", encoding="utf-8") as stream:
            stream.write(source.replace("{{PROJECT_NAME}}", name))
        print(f"写入 {rel}")
    print(f"请在 {root} 运行 make check，确认已接入所需检查。")


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--dir", type=Path, required=True, help="目标工程根目录")
    parser.add_argument("--name", help="项目名，默认取目录名")
    parser.add_argument("--with-map", action="store_true", help="补充模块地图")
    parser.add_argument("--with-ops", action="store_true", help="补充发布与恢复模板")
    parser.add_argument("--force", action="store_true", help="覆盖本次选中的全部模板文件，.gitignore 只追加")
    try:
        initialize(parser.parse_args())
    except (OSError, ValueError) as error:
        sys.exit(f"初始化未完成：{error}")


if __name__ == "__main__":
    main()
