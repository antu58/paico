"""在目标 Git 项目根离线检查测试索引、清单、脚本引用和记录隔离。"""

import argparse
import os
from pathlib import Path
import re
import subprocess
import sys
from urllib.parse import unquote

sys.dont_write_bytecode = True
import runs

TESTS = runs.TESTS
AGENTS = Path("AGENTS.md")
CHARTER = Path("TESTING.md")
INDEX = TESTS / "index.md"
ENV = TESTS / "shared/environment.md"
ENVIRONMENTS = TESTS / "environments"
COMMON = {"shared", "fixtures", "environments", "__pycache__", "node_modules"}
LAYERS = ("api", "ui", "e2e", "evals")
JS = {".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts"}
SUFFIXES = JS | set(".py .sh .bash .zsh .fish .ps1 .bat .cmd .rb .pl .php .lua".split())
DIRECTORY = re.compile(r"^\|\s*`(?:\./|tests/)?([\w.-]+)/`\s*\|")
LINK = re.compile(r"\[[^\]]*\]\(\s*<?([^\s)>]+)>?(?:\s+\"[^\"]*\")?\s*\)")
# 仅识别单行命令的工作目录与边界；不执行 shell，不读取或展开环境变量。
VARIABLE = re.compile(r"\$(?:[A-Za-z_]\w*|\{[^}]+\})/")
TOKEN = re.compile(
    r"(?:\b(?:npm\s+--prefix|pnpm\s+--dir|yarn\s+--cwd)(?:\s+|=)|\(\s*cd\s+)"
    r'''(?P<cwd>"[^"]+"|'[^']+'|[^\s;&|)`]+)(?:\s*&&)?'''
    r"|(?P<end>[`;|)]|&&)"
    r"|(?<![\w./:-])(?P<path>(?:[\w@+.-]+/)+[\w@+.-]+)(?![\w@+./-])"
)
PY_IMPORT = re.compile(r"^\s*(?:from\s+\.?(\w+)\s+import\b|(?:from\s+\.\s+)?import\s+(\w+))", re.M)
JS_IMPORT = re.compile(
    r"^\s*(?!//)(?:(?:import|export)\s+(?:[^;\n]*?\s+from\s+)?"
    r"|(?:[^;\n]*?=\s*)?(?:require|import)\s*\(\s*)"
    r'''['"]\./([^/'"]+)['"]''', re.M)
ITEM = re.compile(r"^\s*(?:[-*+]|\d+[.)])\s+")
MARK = re.compile(r"\[(自动|实拍复核|人工必核)\]")


def is_script(path):
    return (path.name != "__init__.py" and not path.name.endswith((".d.ts", ".md", ".json", ".yaml", ".yml"))
            and (path.suffix.lower() in SUFFIXES or os.access(path, os.X_OK)))


def imported_siblings(entry):
    """仅认已登记入口的同目录直接导入，不递归猜测依赖。"""
    if entry.suffix != ".py" and entry.suffix not in JS:
        return
    source = entry.read_text(encoding="utf-8-sig", errors="replace")
    if entry.suffix == ".py":
        for module, name in PY_IMPORT.findall(source):
            yield (module or name) + ".py"
    else:
        for name in JS_IMPORT.findall(source):
            yield name
            if Path(name).suffix not in JS:
                for suffix in JS:
                    yield name + suffix


def orphan_scripts(folder, refs):
    for parent, files in runs.public_tree(folder):
        if {"shared", "fixtures"}.intersection(parent.relative_to(folder).parts):
            continue
        scripts = {name for name in files if is_script(parent / name)
                   and Path(name).stem != "common" and ".fixture." not in name}
        entries = {name for name in scripts if parent / name in refs}
        if scripts != entries:
            helpers = {dep for entry in entries for dep in imported_siblings(parent / entry)}
            for name in sorted(scripts - entries - helpers):
                yield parent / name


def lines(text):
    """保留行号，不把注释或示例代码块当作登记和清单。"""
    text = re.sub(r"<!--.*?-->", lambda m: "\n" * m[0].count("\n"), text, flags=re.S)
    fence = None
    for num, line in enumerate(text.splitlines(), 1):
        if line.lstrip().startswith(("```", "~~~")):
            token = line.lstrip()[:3]
            fence = None if token == fence else fence or token
        else:
            yield num, line.strip(), bool(fence)


class Audit:
    def __init__(self):
        self.errors = []
        self.warnings = []

    def target(self, base, name, where, script=False):
        path = Path(os.path.normpath(base / name))
        if (path.is_absolute() or ".." in path.parts or {".local", ".runs"}.intersection(path.parts)
                or path.resolve() != path.absolute()):
            self.errors.append(f"{where}：路径越界、私有或经过软链：{path}")
        elif not (path.is_file() if script else path.exists()):
            self.errors.append(f"{where}：{'脚本' if script else '链接目标'}不存在：{path}")
        return path

    def references(self, line, doc, where, module, code):
        refs = set()
        for link in ([] if code else LINK.findall(line)):
            if VARIABLE.match(link) or re.match(r"(?:[a-zA-Z][\w+.-]*:|//|#)", link):
                continue
            name = unquote(re.split(r"[#?]", link)[0])
            refs.add(self.target(doc.parent, name, where))
        if not code and doc == INDEX:
            directory = DIRECTORY.match(line)
            if directory and not (TESTS / directory[1]).is_dir():
                self.errors.append(f"{where}：模块目录不存在：tests/{directory[1]}/")
        if doc == CHARTER:
            return refs
        cwd = None
        for token in TOKEN.finditer(VARIABLE.sub("/", LINK.sub("", line))):
            if token["cwd"]:
                cwd = Path(token["cwd"].strip("'\""))
                continue
            if token["end"]:
                cwd = None
                continue
            path = Path(token["path"].rstrip("."))
            if len(path.parts) < 2:
                continue
            root = path.parts[0]
            base = Path()
            if cwd is not None and root != "tests":
                base = cwd
            elif root == "..":
                base = doc.parent
            elif module and root in LAYERS:
                base = module
            elif doc == INDEX and root == "shared":
                base = TESTS
            # 无扩展名的入口也须显式登记；目录示例以 / 结尾。
            in_layer = root in LAYERS or (root == "tests" and any(p in LAYERS for p in path.parts[:-1]))
            if in_layer or path.suffix.lower() in SUFFIXES:
                refs.add(self.target(base, path, where, script=True))
        return refs

    def document(self, doc, module=None, checklist=False):
        refs = set()
        if not doc.is_file() or doc.resolve() != doc.absolute():
            self.errors.append(f"缺少普通文件或经过软链：{doc}")
            return refs
        text = doc.read_text(encoding="utf-8-sig")
        if doc == CHARTER and not 80 <= len(text.splitlines()) <= 150:
            self.warnings.append("TESTING.md 建议保持 80–150 行，只放流程和目录导航")
        items = 0
        table = None
        for num, line, code in lines(text):
            where = f"{doc}:{num}"
            found = self.references(line, doc, where, module, code)
            refs.update(found)
            if not checklist or code:
                continue
            # 普通说明表不算用例；兼容带覆盖列的旧清单表。
            if not line.startswith("|"):
                table = None
            elif table is None:
                table = "覆盖" in line
                continue
            if not (ITEM.match(line) or (table and not re.fullmatch(r"[|\s:-]+", line))):
                continue
            items += 1
            marks = MARK.findall(line)
            if len(marks) != 1:
                self.errors.append(f"{where}：每项须有且仅有一个覆盖标记 [自动] / [实拍复核] / [人工必核]")
            elif marks[0] in ("自动", "实拍复核"):
                marker = f"[{marks[0]}]"
                selectors = re.findall(r"`([^`]+)`", line.partition(marker)[2])
                # 仅指向说明或截图不算采集入口。
                output = r"\S+\.(?:md|png|jpe?g|webp|gif|mp4)"
                command = any(s.strip() and not re.fullmatch(output, s.strip(), re.I) for s in selectors)
                if not command and not any(p.is_file() and is_script(p) for p in found):
                    missing = "缺采集入口" if marks[0] == "实拍复核" else "缺自动入口"
                    self.errors.append(f"{where}：{marker} {missing}，请写脚本路径或反引号内的命令/原生选择器")
        if checklist and not items:
            self.errors.append(f"{doc}：缺少测试清单条目")
        return refs

    def registered(self, folder, owner, entries):
        if folder.is_symlink() or (folder.exists() and not folder.is_dir()):
            self.errors.append(f"非普通清单目录：{folder}")
            return []
        docs = sorted(folder.glob("*.md"))
        for doc in docs:
            if doc not in entries:
                self.errors.append(f"{owner}：未登记 {doc}")
        return docs

    def module(self, module, entries):
        index = module / "index.md"
        if index not in entries:
            self.errors.append(f"{INDEX}：未登记 {index}")
        refs = self.document(index, module)
        docs = self.registered(module / "checklists", index, refs)
        common = module / "checklist.md"
        if common.exists() or not docs:
            if common not in entries:
                self.errors.append(f"{INDEX}：未登记 {common}")
            docs.append(common)
        for doc in docs:
            links = self.document(doc, module, checklist=True)
            if doc != common and index not in links:
                self.errors.append(f"{doc}：缺少回链 {index}")
            refs.update(links)
        for layer in LAYERS:
            folder = module / layer
            if folder.is_symlink():
                self.errors.append(f"脚本目录不可为软链：{folder}")
                continue
            for path in orphan_scripts(folder, refs):
                self.errors.append(f"孤儿脚本：{path}；请在所属模块索引或清单中引用")

    def agents(self):
        if AGENTS.is_symlink() or not AGENTS.is_file():
            self.warnings.append(f"{AGENTS}：项目根缺少普通文件或为软链；请补充 engineering-test 和 {CHARTER} 指引")
            return
        try:
            text = AGENTS.read_text(encoding="utf-8-sig")
        except (OSError, UnicodeError) as exc:
            self.warnings.append(f"{AGENTS}：无法读取测试指引：{exc}")
            return
        body = "\n".join(line for _, line, code in lines(text) if not code)
        missing = []
        if not re.search(r"(?<![\w-])engineering-test(?![\w-])", body, re.ASCII):
            missing.append("加载 engineering-test")
        # 接受裸文件名和相对链接；链接以目标为准，不把同名标签当作根章程。
        if not re.search(r"(?<![\w./-])(?:\./)?TESTING\.md(?![\w/-]|\.\w)", LINK.sub(r"\1", body), re.ASCII):
            missing.append(f"指向根 {CHARTER}")
        if missing:
            self.warnings.append(f"{AGENTS}：请在正文补充测试指引：{'、'.join(missing)}")

    def project(self):
        self.agents()
        if INDEX not in self.document(CHARTER):
            self.errors.append(f"{CHARTER}：缺少到 {INDEX} 的相对链接")
        entries = self.document(INDEX)
        for required in (CHARTER, ENV):
            if required not in entries:
                self.errors.append(f"{INDEX}：缺少到 {required} 的相对链接")
        public = entries | self.document(ENV)
        if ENV.parent.is_dir() and not ENV.parent.is_symlink():
            for path in sorted(ENV.parent.iterdir()):
                if not path.is_symlink() and path.is_file() and is_script(path) and path not in public:
                    self.warnings.append(f"未登记公共脚本：{path}；请在 {ENV} 或 {INDEX} 中引用")
        if not TESTS.is_dir():
            return
        for doc in self.registered(ENVIRONMENTS, INDEX, entries):
            self.document(doc, checklist=True)
        for module in sorted(TESTS.iterdir()):
            if module.name.startswith(".") or module.name in COMMON or not module.is_dir():
                continue
            if module.is_symlink():
                self.errors.append(f"不检查软链模块：{module}")
                continue
            self.module(module, entries)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--strict", action="store_true", help="警告也判失败")
    args = parser.parse_args()
    audit = Audit()
    try:
        runs.verify()
    except (OSError, ValueError, RuntimeError, subprocess.CalledProcessError) as exc:
        audit.errors.append(f"Git 隔离检查失败：{exc}")
    try:
        if not TESTS.is_symlink():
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
