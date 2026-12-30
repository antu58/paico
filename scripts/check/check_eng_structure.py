#!/usr/bin/env python3
"""检查工程约定的文件、篇幅、栏目和入口，不执行项目命令。"""

import argparse
from pathlib import Path
import re
import sys


# 行内代码的开闭反引号必须等长；只在代码之外识别注释起点。
INLINE_OR_COMMENT = re.compile(r"(?<!`)(`+)(?!`).*?(?<!`)\1(?!`)|<!--")
ITEM = r"(?:[-+*](?=\s|$)|\d+(?:\.(?!\d)|[)、）．]))"  # 认 1.规则，跳过 1.5


def visible_markdown(text):
    """逐行处理围栏和注释；两者内部的另一种标记都只是示例。"""
    fence = None
    in_comment = False
    visible = []
    for line in text.splitlines():
        if fence:
            marker = line.strip()
            if marker.startswith(fence) and not marker.strip(fence[0]):
                fence = None
            continue
        if not in_comment:
            opening = re.match(r"^[ \t]*(`{3,}|~{3,})", line)
            if opening and (opening.group(1)[0] == "~" or "`" not in line[opening.end():]):
                fence = opening.group(1)
                continue
        fragments = []
        while line:
            if in_comment:
                _, close, line = line.partition("-->")
                in_comment = not close
            else:
                comment = next((m for m in INLINE_OR_COMMENT.finditer(line) if m[0] == "<!--"), None)
                if not comment:
                    fragments.append(line)
                    break
                fragments.append(line[:comment.start()])
                line = line[comment.end():]
                in_comment = True
        visible.append("".join(fragments))
    return "\n".join(visible)


def has_body(line):
    content = re.sub(rf"^(?:(?:{ITEM}|\[[ xX]\])\s*)+", "", line.strip())
    return bool(content.strip(" \t-*_|~`:"))  # 排除分隔线，保留行内代码中的字面量


def item_count(text):
    return sum(has_body(line) for line in text.splitlines() if re.match(ITEM, line.lstrip()))


def sections(text):
    parts = re.split(r"^ {0,3}#{1,6}[ \t]+(.+)$", text, flags=re.M)
    return list(zip(parts[1::2], parts[2::2]))


def has_red_rule(body):
    if item_count(body):
        return True
    # 表头、分隔行不算条款，只认其后同列数的非空数据行。
    previous = width = 0
    for line in body.splitlines():
        if "|" not in line:
            previous = width = 0
            continue
        cells = [cell.strip() for cell in line.strip().strip("|").split("|")]
        if width == len(cells) and all(cells) and any(map(has_body, cells)):
            return True
        if previous == len(cells) and all(re.fullmatch(r":?-+:?", cell) for cell in cells):
            width = len(cells)
        previous = len(cells)
    return False


def check(root):
    errors = []

    def read(name, optional=False, limit=None, kib=None):
        path = root / name
        if name == ".gitignore" and path.is_symlink():
            errors.append("Git 不读取软链形式的 .gitignore，请改用普通文件。")
            return None
        if optional and not path.exists() and not path.is_symlink():
            return None
        try:
            data = path.read_bytes()
            text = data.decode("utf-8-sig")
        except (OSError, UnicodeError):
            errors.append(f"{name} 缺失或无法读取，请提供可读的 UTF-8 文件。")
            return None
        if kib and len(data) > kib * 1024:
            errors.append(f"{name} 超过 {kib} KiB，请移出详细材料并保留关键步骤。")
        if name.endswith(".md"):
            text = visible_markdown(text)
        if limit and sum(bool(line.strip()) for line in text.splitlines()) > limit:
            errors.append(f"{name} 请精简到 {limit} 个非空行以内。")
        return text

    agents = read("AGENTS.md", limit=120, kib=6)
    if agents is not None and not any(
        "红灯权限" in title and has_red_rule(body) for title, body in sections(agents)
    ):
        errors.append("AGENTS.md 请保留“红灯权限”标题，并在其下用列表或表格写明至少一条红灯条款。")
    count = item_count(read("PREFERENCES.md") or "")
    if count > 30:
        errors.append(f"PREFERENCES.md 共 {count} 条，最多 30 条。请转为自动检查、合并同类或清理过时项。")

    read("MAP.md", optional=True, limit=160, kib=10)
    ops = read("OPS.md", optional=True, limit=120, kib=6)
    if ops is not None:
        headings = [title for title, body in sections(ops) if any(map(has_body, body.splitlines()))]
        for label in ("停机", "回滚", "数据补救"):
            if not any(label in title for title in headings):
                errors.append(f"OPS.md 请补齐含“{label}”的标题，并在正文写出具体步骤。")

    ignore = read(".gitignore")
    if ignore is not None:
        # 保守地要求最后一条反向规则后有明确声明，不模拟完整 Git 匹配语法。
        rules = [line.rstrip(" ") for line in ignore.splitlines()]
        last_negation = max((i for i, rule in enumerate(rules) if rule.startswith("!")), default=-1)
        if not {".local/", "/.local/"}.intersection(rules[last_negation + 1:]):
            errors.append("请在 .gitignore 末尾单独加一行 .local/，放在所有 ! 规则之后。")
    if not (root / "tests").is_dir():
        errors.append("缺少 tests/ 目录，请创建并接入项目测试。")
    makefile = read("Makefile")
    if makefile is not None and not re.search(r"^check[ \t]*:(?!:*=)", makefile, re.M):
        errors.append("请在 Makefile 中定义 check: 目标，统一运行结构检查和项目测试。")
    return errors


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dir", type=Path, default=Path.cwd(), help="工程根目录，默认当前目录")
    errors = check(parser.parse_args().dir)
    for error in errors:
        print(f"结构检查失败：{error}", file=sys.stderr)
    if errors:
        return 1
    print("工程结构检查通过。功能、收益和发布条件需另行验证。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
