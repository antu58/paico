"""在目标 Git 根目录离线校验架构入口、信条、错题和 Markdown 引用。"""

import argparse
from functools import lru_cache
from html import unescape
import os
from pathlib import Path
import re
import subprocess
import unicodedata
from urllib.parse import unquote

CHARTER = Path("ARCHITECTURE.md")
AGENTS = Path("AGENTS.md")
ARCH = Path("arch")
FIELDS = ("编号与状态", "原设计设想", "真实代价", "现行红线")
ITEM = re.compile(r"^(?:[-+*]|\d+[.)])\s+(.+)")
DECISION = re.compile(r"(AL-\d{3,})\s*·\s*(Superseded|Avoided)")
LINK = re.compile(r'\[[^\]]*\]\(\s*(<[^>]+>|(?:[^\s()]|\([^()]*\))+)'
                  r'''(?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?\s*\)''')
DEFINITION = re.compile(r"^\[([^]]+)\]:\s*(<[^>]+>|\S+)")
REFERENCE = re.compile(r"\[([^]]+)\]\[([^]]*)\]")


def rows(text):
    """忽略示例和注释，保留文件行号。"""
    text = re.sub(r"<!--.*?(?:-->|\Z)", lambda m: "\n" * m[0].count("\n"), text, flags=re.S)
    fence = ""
    for num, raw in enumerate(text.splitlines(), 1):
        line = raw.strip()
        if fence:
            if line.startswith(fence) and not line.strip(fence[0]):
                fence = ""
        elif match := re.match(r"^(`{3,}|~{3,})", line):
            fence = match[1]
        elif line:
            yield num, line


@lru_cache(maxsize=None)
def anchors(path):
    """GitHub 常用标题、显式 HTML 锚点与重名后缀。"""
    found = set()
    previous = (0, "")
    for num, line in rows(path.read_text(encoding="utf-8-sig")):
        found.update(re.findall(r'''<a\s+(?:id|name)=["']([^"']+)["']''', line, re.I))
        heading = re.match(r"^#{1,6}\s+(.+)", line)
        if heading:
            title = re.sub(r"\s+#+$", "", heading[1])
        elif re.fullmatch(r"=+|-+", line) and previous[0] == num - 1:
            title = previous[1]
        else:
            previous = (num, line)
            continue
        title = re.sub(r"!?\[([^]]*)\]\([^)]+\)", r"\1", title)
        title = re.sub(r"<[^>]+>", "", title)
        title = re.sub(r"(?<!\w)(_+)(.+?)\1(?!\w)", r"\2", title)
        base = "".join(c for c in unescape(title).strip().lower()
                       if c in " -_" or unicodedata.category(c)[0] in "LMN").replace(" ", "-")
        slug = base
        suffix = 0
        while slug in found:
            suffix += 1
            slug = f"{base}-{suffix}"
        found.add(slug)
    return found


def local(path):
    return (not path.is_absolute() and ".." not in path.parts
            and not any(p.startswith(".") for p in path.parts)
            and path.resolve() == path.absolute())


def meaningful(value):
    return value.strip(" *`。.,，；;：:—-…_？?").lower() not in {"", "待补", "待定", "todo", "tbd", "n/a"}


class Audit:
    def __init__(self):
        self.errors = []
        self.warnings = []
        self.hints = []

    def agents(self):
        if AGENTS.is_symlink() or not AGENTS.is_file():
            self.errors.append("缺少普通文件 AGENTS.md")
            return
        text = "\n".join(line for _, line in rows(AGENTS.read_text(encoding="utf-8-sig")))
        trigger = r"架构|立项|评审|巡检|重构|生产|architecture\b|review|refactor"
        if not (re.search(r"(?<![\w-])engineering-arch(?![\w-])", text, re.ASCII)
                and re.search(r"\bARCHITECTURE\.md\b", text, re.ASCII)
                and re.search(trigger, text.replace("ARCHITECTURE.md", ""), re.I)):
            self.errors.append("AGENTS.md：请写明架构触发条件、加载 engineering-arch 并先读 ARCHITECTURE.md")

    def charter(self, lines):
        sections = {}
        section = None
        for num, line in lines:
            if heading := re.match(r"^##\s+(.+)", line):
                title = heading[1]
                section = next((key for key in ("产品目标", "核心信条", "错题本") if key in title), None)
                if re.search(r"\bTenets\b", title, re.I):
                    section = "核心信条"
                if section:
                    sections.setdefault(section, [])
            elif line.startswith("### "):
                section = None
            elif section:
                sections[section].append((num, line))
        if not any(meaningful(line) for _, line in sections.get("产品目标", [])):
            self.errors.append("ARCHITECTURE.md：缺少产品目标章节或北极星承诺正文")
        if len(sections) == 3 and list(sections) != ["产品目标", "核心信条", "错题本"]:
            self.errors.append("ARCHITECTURE.md：依次写产品目标、核心信条、架构错题本")
        tenets = [(num, item[1]) for num, line in sections.get("核心信条", []) if (item := ITEM.match(line))]
        if not tenets:
            self.errors.append("ARCHITECTURE.md：缺少核心信条章节或列表")
        elif not 5 <= len(tenets) <= 7:
            self.warnings.append("ARCHITECTURE.md：建议保留 5–7 条核心信条")
        for num, item in tenets:
            if not meaningful(item):
                self.errors.append(f"{CHARTER}:{num}：信条内容为空或仍是占位符")
            elif not re.search(r"接受|放弃|宁可|宁愿|换取|代价|即使|而非|舍弃|承担", item):
                self.hints.append(f"{CHARTER}:{num}：请确认信条写清了取舍和代价")
        self.lessons(sections.get("错题本", []))

    def lessons(self, lines):
        # 保留空表，避免要求新项目虚构历史。每项从「编号与状态」起计。
        seen = set()
        fields = {}
        header = False
        for num, line in lines:
            if not line.startswith("|"):
                continue
            if re.fullmatch(r"\|[ :\-]+\|[ :\-]+\|?", line):
                header = True
                continue
            if not header:
                continue
            key, sep, value = line.strip("|").partition("|")
            key = key.strip(" *`")
            value = value.strip(" *`")
            where = f"{CHARTER}:{num}"
            if not sep or not meaningful(value) or key not in (*FIELDS, "证据"):
                self.errors.append(f"{where}：错题字段缺失、为空或无法识别")
                continue
            if key == FIELDS[0]:
                if fields:
                    self.complete(fields)
                fields = {}
                decision = DECISION.fullmatch(value)
                if not decision:
                    self.errors.append(f"{where}：错题编号与状态须为 AL-NNN · Superseded 或 Avoided")
                elif decision[1] in seen:
                    self.errors.append(f"{where}：重复编号 {decision[1]}")
                else:
                    seen.add(decision[1])
            elif not fields or key in fields:
                self.errors.append(f"{where}：错题缺少编号与状态或重复字段 {key}")
            fields[key] = num
        if fields:
            self.complete(fields)
        if not header:
            self.errors.append("ARCHITECTURE.md：缺少架构错题本两列速查表")

    def complete(self, fields):
        for key in FIELDS:
            if key not in fields:
                self.errors.append(f"{CHARTER}:{min(fields.values())}：错题缺少{key}")

    def links(self, doc, lines):
        definitions = {m[1].casefold() for _, line in lines if (m := DEFINITION.match(line))}
        for num, line in lines:
            visible = re.sub(r"(`+).*?\1", "", line)
            for label, ref in REFERENCE.findall(visible):
                if (ref or label).casefold() not in definitions:
                    self.errors.append(f"{doc}:{num}：未定义的链接引用：{ref or label}")
            targets = LINK.findall(visible)
            if definition := DEFINITION.match(visible):
                targets.append(definition[2])
            for link in targets:
                link = unescape(link.strip("<>"))
                if re.match(r"(?:[a-zA-Z][\w+.-]*:|//)", link):
                    continue
                url, _, fragment = link.partition("#")
                name = unquote(url.partition("?")[0])
                path = Path(os.path.normpath(doc.parent / name)) if name else doc
                anchor = unquote(fragment)
                where = f"{doc}:{num}"
                if not local(path) or not (path.is_file() or path.is_dir()):
                    self.errors.append(f"{where}：链接目标不存在、越界或经过软链：{path}")
                elif anchor and path.suffix.lower() in {".md", ".markdown"} and anchor not in anchors(path):
                    self.errors.append(f"{where}：锚点不存在：{path}#{anchor}")

    def document(self, path):
        if not local(path) or not path.is_file():
            self.errors.append(f"缺少普通文件或经过软链：{path}")
            return
        text = path.read_text(encoding="utf-8-sig")
        lines = list(rows(text))
        if path == CHARTER:
            count = len(text.splitlines())
            if count > 220:
                self.errors.append(f"{path}：{count} 行，超过 220 行硬上限")
            elif count > 150:
                self.warnings.append(f"{path}：{count} 行，超过 150 行建议上限")
            self.charter(lines)
        self.links(path, lines)

    def project(self):
        git = subprocess.run(["git", "rev-parse", "--show-toplevel"], capture_output=True, text=True)
        if git.returncode or Path(git.stdout.strip()).resolve() != Path.cwd():
            self.errors.append("请在目标 Git 仓库根目录执行")
            return
        self.agents()
        self.document(CHARTER)
        if ARCH.is_symlink() or (ARCH.exists() and not ARCH.is_dir()):
            self.errors.append("arch/ 必须是普通目录")
            return
        for path in sorted(ARCH.rglob("*")):
            if path.is_symlink():
                self.errors.append(f"不检查软链：{path}")
            elif path.suffix.lower() in {".md", ".markdown"}:
                self.document(path)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--strict", action="store_true", help="警告也判失败")
    args = parser.parse_args()
    audit = Audit()
    try:
        audit.project()
    except (OSError, ValueError, RuntimeError) as exc:
        audit.errors.append(f"无法检查项目：{exc}")
    for label, messages in (("错误", audit.errors), ("警告", audit.warnings), ("提示", audit.hints)):
        for message in messages:
            print(f"{label}：{message}")
    print(f"汇总：{len(audit.errors)} 个错误，{len(audit.warnings)} 个警告")
    return int(bool(audit.errors or (args.strict and audit.warnings)))


if __name__ == "__main__":
    raise SystemExit(main())
