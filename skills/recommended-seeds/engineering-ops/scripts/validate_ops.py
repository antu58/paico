"""在 Git 项目根离线检查运维入口、环境契约、手册、脚本与记录隔离。"""

import argparse
from functools import lru_cache
from html import unescape
import os
from pathlib import Path
import re
import subprocess
import sys
import unicodedata
from urllib.parse import unquote

sys.dont_write_bytecode = True
import ops_runs

OPS = Path("ops")
AGENTS = Path("AGENTS.md")
CHARTER = Path("OPS.md")
INDEX = OPS / "index.md"
SHARED = OPS / "shared"
STANDARDS = {SHARED / "standards.md", SHARED / "architecture.md"}
ENVIRONMENTS = OPS / "environments"
RUNBOOKS = OPS / "runbooks"
SCRIPT_DIRS = {SHARED, OPS / "scripts"}
PRIVATE = {".git", ".ops.local", ".local", ".runs"}
SUFFIXES = set((".py .sh .bash .zsh .fish .ps1 .bat .cmd .rb .pl .php .lua "
                ".js .jsx .mjs .cjs .ts .tsx .mts .cts").split())
LINK = re.compile(r'(?<!!)\[[^\]]*\]\(\s*<?([^\s)>]+)>?(?:\s+"[^"]*")?\s*\)')
DEFINITION = re.compile(r"^\[[^]]+\]:\s*<?([^\s>]+)>?")
VARIABLE = re.compile(r"\$(?:[A-Za-z_]\w*|\{[^}]+\})/")
# 只识别常见命令的工作目录与边界，不执行命令或展开环境变量。
TOKEN = re.compile(
    r"(?:(?P<cd>\bcd\s+)|\b(?:npm\s+--prefix|pnpm\s+--dir|yarn\s+--cwd)(?:\s+|=))"
    r'''(?P<cwd>"[^"]+"|'[^']+'|[^\s;&|)`]+)'''
    r"|(?P<end>[`;|)]|&&)"
    r'''|\b(?:python[\d.]*|node|bash|sh|zsh|pwsh)\s+["']?(?P<file>[\w@+.-]+\.[a-zA-Z]+)(?![\w@+./-])'''
    r"|(?<![\w./:$-])(?P<path>(?:[\w@+.-]+/)+[\w@+.-]+)(?![\w@+./-])"
)
ITEM = re.compile(r"^(?:[-*+]|\d+[.)])\s+")
MARK = re.compile(r"\[(只读核验|漂移检查|受控变更|人工必核)\]")
SECTIONS = (
    ("授权前提", r"授权"), ("只读前检", r"前检|预检|基线"),
    ("备份验证", r"备份"), ("最小受控变更", r"受控变更|最小变更"),
    ("独立回读与漂移复核", r"(?=.*(?:回读|核验|验证))(?=.*漂移)"),
    ("止损与回退", r"回退|回滚"),
)
READ_ONLY_SECTIONS = SECTIONS[:2] + (
    ("只读排查", r"只读(?:排查|排障|诊断)"), ("停止条件", r"停止|中止|终止"),
)
READ_ONLY = re.compile(r"^(?:#\s+.*|(?:手册)?类型[：:]\s*纯?)(?<!非)只读(?:排障|诊断|排查)(?:手册)?(?:[：:].+)?$")


def lines(text):
    """保留诊断行号；注释和代码示例不能充当清单、章节或文档互链。"""
    text = re.sub(r"<!--.*?(?:-->|\Z)", lambda m: "\n" * m[0].count("\n"), text, flags=re.S)
    fence = None
    for num, raw in enumerate(text.splitlines(), 1):
        line = raw.strip()
        if line.startswith(("```", "~~~")):
            fence = None if line[:3] == fence else fence or line[:3]
        elif line:
            yield num, line, bool(fence)


@lru_cache(maxsize=None)
def anchors(doc):
    """按 GitHub 常见标题规则生成锚点；重名按出现顺序追加 -1、-2。"""
    found = set()
    previous = (0, "")
    for num, line, code in lines(doc.read_text(encoding="utf-8-sig")):
        if code:
            continue
        found.update(re.findall(r'''<a\s+(?:id|name)=["']([^"']+)["']''', line, re.I))
        heading = re.match(r"^#{1,6}\s+(.+)", line)
        if heading:
            title = re.sub(r"\s+#+$", "", heading[1])
        elif re.fullmatch(r"=+|-+", line) and previous[0] == num - 1 and previous[1]:
            title = previous[1]  # Setext 标题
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


def is_script(path):
    return (path.name != "__init__.py" and not path.name.endswith((".d.ts", ".md", ".json", ".yaml", ".yml"))
            and (path.suffix.lower() in SUFFIXES or os.access(path, os.X_OK)))


def script_paths(line, doc, directory):
    paths = []
    prefix = None
    for token in TOKEN.finditer(VARIABLE.sub("/", LINK.sub("", line))):
        if token["cwd"]:
            cwd = (directory or Path()) / token["cwd"].strip("'\"")
            if token["cd"]:
                directory = cwd
            else:
                prefix = cwd
            continue
        if token["end"]:
            prefix = None
            if token["end"] in "`)":
                directory = None
            continue
        path = Path((token["path"] or token["file"]).rstrip("."))
        root = path.parts[0] if path.parts else ""
        base = Path()
        if root != "ops" and (prefix or directory):
            base = prefix or directory
        elif root == "..":
            base = doc.parent
        elif doc == INDEX and root == "shared":
            base = OPS
        # 变量工作目录不在本仓解析范围；仓库 ops/ 路径仍单独核对。
        if base.is_absolute():
            continue
        target = base / path
        if path.suffix.lower() in SUFFIXES or (target.parent in SCRIPT_DIRS and not path.suffix):
            paths.append(target)
    return paths, directory


def public_files():
    """仅枚举公共文件名；不跟随软链，不进入运行记录或依赖目录。"""
    def fail(error):
        raise error

    for root, dirs, files in os.walk(OPS, onerror=fail):
        parent = Path(root)
        if os.path.lexists(parent / ".git"):
            raise ValueError(f"不支持嵌套 Git 仓库：{parent}")
        dirs[:] = sorted(name for name in dirs if name not in PRIVATE | {"node_modules", ".venv", "__pycache__"}
                         and not (parent / name).is_symlink())
        for name in sorted(files):
            yield parent / name


class Audit:
    def __init__(self):
        self.errors = []
        self.warnings = []

    def agents(self):
        if AGENTS.is_file() and not AGENTS.is_symlink():
            text = "\n".join(line for _, line, code in lines(AGENTS.read_text(encoding="utf-8-sig")) if not code)
            trigger = (r"运维|环境|排障|备份|升级|变更|漂移|发布|部署|回退|回滚|"
                       r"operations|environment|troubleshoot|backup|drift|deploy|release|rollback")
            missing = [name for name in ("engineering-ops", "OPS.md", "ops/index.md")
                       if not re.search(r"\b" + re.escape(name) + r"\b", text, re.ASCII)]
            if not re.search(trigger, text, re.I):
                missing.append("运维触发条件")
            if not missing:
                return
            reason = "缺少指路：" + "、".join(missing)
        else:
            reason = "缺失或不是普通文件"
        self.warnings.append(f"根 AGENTS.md {reason}；请用 2–3 行写明运维触发条件、先加载 engineering-ops 并按 OPS.md → ops/index.md 执行")

    def target(self, path, where, script=False):
        path = Path(os.path.normpath(path))
        if (path.is_absolute() or ".." in path.parts or PRIVATE.intersection(path.parts)
                or path.resolve() != path.absolute()):
            self.errors.append(f"{where}：路径越界、私有或经过软链：{path}")
        elif not (path.is_file() if script or path.suffix.lower() == ".md" else path.exists()):
            self.errors.append(f"{where}：{'脚本' if script else '链接目标'}不存在：{path}")
        else:
            return path

    def environment(self, doc, rows):
        boundaries = set()
        items = []
        tables = []
        drift = False
        for num, line, code in rows:
            if code:
                continue
            boundary = re.match(r"^[#|*\s]*(允许|禁止)(?=.*[^\s|*：:])", line)
            if boundary:
                boundaries.add(boundary[1])
            if ITEM.match(line):
                items.append((num, line))
            elif line.startswith("|"):
                if not tables or tables[-1][-1][0] != num - 1:
                    tables.append([])
                tables[-1].append((num, line))
        # 以数据行中的实际标记识别整张清单，首行漏标也不能跳过。
        for table in tables:
            data = table[2:] if len(table) >= 2 and re.fullmatch(r"[|\s:-]+", table[1][1]) else table
            if any(MARK.search(line) for _, line in data):
                items.extend(data)
        for num, line in items:
            marks = MARK.findall(line)
            if len(marks) != 1 or not MARK.sub("", ITEM.sub("", line)).strip(" |"):
                self.errors.append(f"{doc}:{num}：每项须有判据且恰选一个标记 [只读核验] / [漂移检查] / [受控变更] / [人工必核]")
            elif marks[0] == "漂移检查":
                drift = True
        for label in ("允许", "禁止"):
            if label not in boundaries:
                self.errors.append(f"{doc}：缺少{label}操作边界")
        if not drift:
            self.errors.append(f"{doc}：缺少 [漂移检查] 清单项")

    def runbook(self, doc, rows):
        headings = []
        read_only = change = False
        for num, line, code in rows:
            if not code and not headings and READ_ONLY.fullmatch(line):
                read_only = True
            if not code and ("[受控变更]" in line or re.match(
                    r"^#{1,2}\s+.*(?:受控变更|最小变更|(?:变更|部署|发布|回退|回滚)(?:步骤|操作|执行|$))", line)):
                change = True
            if not code and re.match(r"^##\s+", line):
                headings.append((num, line, False))
            elif headings and not headings[-1][2]:
                headings[-1] = (*headings[-1][:2], True)
        start = 0
        # 只接受显式声明。出现写操作章节或标记时仍须核齐变更六节。
        sections = READ_ONLY_SECTIONS if read_only and not change else SECTIONS
        for label, pattern in sections:
            for pos in range(start, len(headings)):
                num, line, content = headings[pos]
                if re.search(pattern, line):
                    if not content:
                        self.errors.append(f"{doc}:{num}：{label}章节为空")
                    start = pos + 1
                    break
            else:
                self.errors.append(f"{doc}：缺少或顺序错误的二级章节：{label}")

    def document(self, doc):
        refs = set()
        if doc.resolve() != doc.absolute() or not doc.is_file():
            self.errors.append(f"缺少普通文件或经过软链：{doc}")
            return refs
        text = doc.read_text(encoding="utf-8-sig")
        if doc == CHARTER and not 80 <= len(text.splitlines()) <= 150:
            self.warnings.append("OPS.md 建议保持 80–150 行，只放流程和目录导航")
        rows = list(lines(text))
        directory = previous = None
        for num, line, code in rows:
            where = f"{doc}:{num}"
            if not code:
                visible = re.sub(r"`[^`]*`", "", line)
                for link in LINK.findall(visible) + DEFINITION.findall(visible):
                    if VARIABLE.match(link) or re.match(r"(?:[a-zA-Z][\w+.-]*:|//)", link):
                        continue
                    url, _, fragment = link.partition("#")
                    name = unquote(url.partition("?")[0])
                    path = doc.parent / name if name else doc
                    target = self.target(path, where, path.suffix.lower() in SUFFIXES)
                    if not target:
                        continue
                    anchor = unquote(fragment)
                    if anchor and target.suffix.lower() == ".md" and anchor not in anchors(target):
                        self.errors.append(f"{where}：标题锚点不存在：{target}#{anchor}")
                    refs.add(target)
            # 只在同一代码块内延续 cd；npm --prefix 等只作用于当前命令。
            if not code or previous != num - 1:
                directory = None
            paths, directory = script_paths(line, doc, directory)
            previous = num if code else None
            for path in paths:
                refs.add(self.target(path, where, script=True))
        refs.discard(None)
        if doc.parent in (ENVIRONMENTS, RUNBOOKS):
            if INDEX not in refs:
                self.errors.append(f"{doc}：缺少回链 {INDEX}")
            if doc.parent == ENVIRONMENTS:
                self.environment(doc, rows)
            else:
                self.runbook(doc, rows)
                if not any(p.parent == ENVIRONMENTS and p.suffix == ".md" for p in refs):
                    self.errors.append(f"{doc}：缺少适用环境链接 {ENVIRONMENTS}/*.md")
        return refs

    def project(self):
        self.agents()
        if INDEX not in self.document(CHARTER):
            self.errors.append(f"{CHARTER}：缺少到 {INDEX} 的相对链接")
        entries = self.document(INDEX)
        if CHARTER not in entries:
            self.errors.append(f"{INDEX}：缺少到 {CHARTER} 的相对链接")
        if not STANDARDS.intersection(entries):
            self.errors.append(f"{INDEX}：请链接 shared/standards.md 或 shared/architecture.md")
        for folder in (SHARED, OPS / "scripts", ENVIRONMENTS, RUNBOOKS):
            ops_runs.check_directory(folder)
        public = set(entries)
        scripts = []
        registered = set()
        for path in public_files():
            if path.name.lower() in {"ops_runs.py", "validate_ops.py"}:
                self.errors.append(f"禁止复制 Skill 脚本到业务仓：{path}；请直接调用 $SKILL_DIR/scripts/ 下的已安装脚本")
            elif path.suffix == ".md" and path != INDEX:
                refs = self.document(path)
                if path in STANDARDS and path in entries:
                    public.update(refs)
                if path.parent in (ENVIRONMENTS, RUNBOOKS):
                    registered.add(path.parent)
                    if path not in entries:
                        self.errors.append(f"{INDEX}：未登记 {path}")
            elif path.parent in SCRIPT_DIRS and is_script(path):
                scripts.append(path)
        for folder in (ENVIRONMENTS, RUNBOOKS):
            if folder not in registered:
                self.errors.append(f"{folder}：至少需要一份 .md 文档")
        for path in scripts:
            if path not in public:
                self.errors.append(f"未登记公共脚本：{path}；请在 {INDEX} 或公共标准中引用")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--strict", action="store_true", help="警告也判失败")
    args = parser.parse_args()
    audit = Audit()
    try:
        ops_runs.verify(require_local=False)
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as exc:
        audit.errors.append(f"Git 隔离检查失败：{exc}")
    try:
        ops_runs.check_directory(OPS)
        audit.project()
    except (OSError, ValueError, RuntimeError) as exc:
        audit.errors.append(f"无法检查文档或目录：{exc}")
    for label, messages in (("错误", audit.errors), ("警告", audit.warnings)):
        for msg in messages:
            print(f"{label}：{msg}")
    print(f"汇总：{len(audit.errors)} 个错误，{len(audit.warnings)} 个警告")
    return int(bool(audit.errors or (args.strict and audit.warnings)))


if __name__ == "__main__":
    sys.exit(main())
