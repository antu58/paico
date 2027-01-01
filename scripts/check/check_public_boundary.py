#!/usr/bin/env python3
"""开源仓轻量防泄密与商业边界门禁（零外部与商业仓依赖）。"""

import argparse
import ast
import os
from pathlib import Path
import re
import subprocess
import sys


FORBIDDEN_PREFIXES = (
    "commercial/",
    "ci_scripts/",
    "deploy/commercial/",
    "deploy/testflight/",
    "PaiCo.xcworkspace/",
    "apps/mobile/ios/PaiCo.xcworkspace/",
    "apps/web/src/commercial/",
    "apps/desktop/commercial/",
)

OSS_EDITION_ALLOWLIST = {
    "apps/mobile/android/app/edition/main/AppEdition.kt",
    "apps/mobile/android/app/edition/test/AppEditionTest.kt",
    "apps/mobile/ios/Application/AppEdition.swift",
    "apps/mobile/ios/ApplicationTests/AppFixture.swift",
}

REQUIRED_OSS_ANCHORS = (
    "server/entry.go",
    "apps/mobile/android/app/edition/main/AppEdition.kt",
    "apps/mobile/ios/Application/AppEdition.swift",
)

FORBIDDEN_EXACT = {
    ".gitmodules",
    "commercial",
    "ci_scripts",
    "PaiCo.xcworkspace",
    "apps/mobile/ios/ApplicationFactory.swift",
}

FORBIDDEN_PATH_PATTERNS = (
    re.compile(r"^apps/mobile/android/app/edition/"),
    re.compile(r"^apps/mobile/ios/(?:Application|ApplicationTests|ApplicationUITests)/"),
    re.compile(r"^server/commercial_.*\.go$"),
    re.compile(r"(?:^|/)public\.lock\.json$"),
    re.compile(r"(?:^|/)commercial\.bundle(?:\.sha256)?$"),
)

SELF_PATHS = {
    "scripts/check/check_public_boundary.py",
    "scripts/test_public_boundary.py",
}

SOURCE_SUFFIXES = {
    ".go",
    ".ts",
    ".tsx",
    ".js",
    ".jsx",
    ".mjs",
    ".cjs",
    ".py",
    ".swift",
    ".kt",
    ".kts",
}

# 覆盖静态导入、无空格导入与常量模板串；不推演任意运行时动态字符串拼接。
JS_COMMERCIAL_IMPORT = re.compile(
    r"""(?:\bfrom\s*|\bimport\s*|\bimport\s*\(\s*|\brequire\s*\(\s*)(['"`])(?:\.\.?/|@?[^'"`\n]*/)?commercial(?:/[^'"`\n]*)?\1"""
)

COMMERCIAL_WIRING_PATTERNS = (
    (
        "商业专用 API 路由",
        re.compile(
            r"/api/v1/(?:pc|commercial|billing|subscriptions|payments|orders|broker|device-usage|desktop-usage)(?:/|[\"'`\s?]|$)"
        ),
    ),
    (
        "商业内部控制路由",
        re.compile(r"/internal/(?:device-usage|capacity)(?:/|[\"'`\s?]|$)"),
    ),
    ("商业付费/结账端点", re.compile(r"https?://(?:buy|checkout|api)\.stripe\.com/")),
    ("商业内部模块路径", re.compile(r"\bcommercial/(?:services|deviceusage|ui|host|runtime|cmd|deploy)/")),
    ("诊断/遥测上传端点", re.compile(r"/api/v1/(?:telemetry|diagnostics/upload)(?:/|[\"'`\s?]|$)")),
)

SECRET_TOKEN_PATTERNS = (
    ("疑似 GitHub 个人令牌", re.compile(r"\bgh[pousr]_[A-Za-z0-9]{36}\b")),
    ("疑似 Stripe 线上密钥", re.compile(r"\bsk_live_[A-Za-z0-9]{16,}\b")),
    ("疑似 AWS 长期访问密钥", re.compile(r"\bAKIA[0-9A-Z]{16}\b")),
)

EMAIL_DOMAIN_RE = re.compile(r"[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+)")
RESERVED_TEST_DOMAINS = {"example.com", "example.org", "example.net", "example.test"}
RESERVED_TEST_SUFFIXES = (".test", ".invalid", ".localhost", ".example")

KT_SUBSCRIPTION_DECL = re.compile(r"\b(?:val|var)\s+subscription\b")
KT_SUBSCRIPTION_NULL = re.compile(
    r"^[ \t]*val[ \t]+subscription[ \t]*:[ \t]*SeatSubscription\?[ \t]*=[ \t]*null[ \t]*;?[ \t]*$",
    re.M,
)
KT_SUBSCRIPTIONS_DECL = re.compile(r"\b(?:val|var)\s+subscriptions\b")
KT_SUBSCRIPTIONS_EMPTY = re.compile(
    r"^[ \t]*val[ \t]+subscriptions(?:[ \t]*:[ \t]*Set<String>)?[ \t]*=[ \t]*emptySet(?:<String>)?[ \t]*\([ \t]*\)[ \t]*;?[ \t]*$",
    re.M,
)
KT_NEXT_STMT_RE = re.compile(
    r"^(?:(?:val|var|const|fun|internal|private|public|protected|override|object|class|interface|typealias|@)\b|\})"
)

SWIFT_SUBSCRIPTION_DECL = re.compile(r"\b(?:var|let)\s+seatSubscription\b")
SWIFT_SUBSCRIPTION_NIL = re.compile(
    r"\bvar\s+seatSubscription\s*:\s*SeatSubscription\?\s*\{\s*(?:return\s+)?nil\s*;?\s*\}"
)
SWIFT_SUBSCRIPTIONS_DECL = re.compile(r"\b(?:let|var)\s+subscriptions\b")
SWIFT_SUBSCRIPTIONS_EMPTY = re.compile(
    r"^[ \t]*static[ \t]+let[ \t]+subscriptions[ \t]*:[ \t]*Set<String>[ \t]*=[ \t]*\[[ \t]*\][ \t]*;?[ \t]*$",
    re.M,
)
SWIFT_NEXT_STMT_RE = re.compile(
    r"^(?:(?:static|let|var|func|enum|struct|class|extension|typealias|private|internal|public|fileprivate|open|@)\b|\})"
)


def is_forbidden_path(rel_path):
    norm = rel_path
    while norm.startswith("./"):
        norm = norm[2:]
    if norm in OSS_EDITION_ALLOWLIST:
        return False
    if norm in FORBIDDEN_EXACT:
        return True
    if any(norm.startswith(prefix) for prefix in FORBIDDEN_PREFIXES):
        return True
    return any(pattern.search(norm) for pattern in FORBIDDEN_PATH_PATTERNS)


def is_reserved_test_domain(domain):
    lower = domain.lower().rstrip(".")
    return lower in RESERVED_TEST_DOMAINS or any(lower.endswith(suffix) for suffix in RESERVED_TEST_SUFFIXES)


def load_deny_domains(deny_file=None):
    domains = []
    env_raw = os.environ.get("PAICO_BOUNDARY_DENY_DOMAINS", "")
    for item in env_raw.split(","):
        token = item.strip().lower()
        if token:
            domains.append(token)
    if deny_file is not None:
        for line in Path(deny_file).read_text(encoding="utf-8").splitlines():
            token = line.strip().lower()
            if token and not token.startswith("#"):
                domains.append(token)
    return tuple(dict.fromkeys(domains))


def _strip_c_comments(text, *, nested_block=False, allow_backtick=False):
    """剥离 // 与 /* */ 注释，保留引号字符串内容不被误删。"""
    out = []
    i = 0
    n = len(text)
    while i < n:
        ch = text[i]
        nxt = text[i + 1] if i + 1 < n else ""
        if ch == "/" and nxt == "/":
            i += 2
            while i < n and text[i] != "\n":
                i += 1
            continue
        if ch == "/" and nxt == "*":
            depth = 1
            i += 2
            while i < n and depth > 0:
                if nested_block and text[i] == "/" and i + 1 < n and text[i + 1] == "*":
                    depth += 1
                    i += 2
                elif text[i] == "*" and i + 1 < n and text[i + 1] == "/":
                    depth -= 1
                    i += 2
                else:
                    if text[i] == "\n":
                        out.append("\n")
                    i += 1
            out.append(" ")
            continue
        if ch in ('"', "'") or (allow_backtick and ch == "`"):
            quote = ch
            out.append(ch)
            i += 1
            while i < n:
                c = text[i]
                out.append(c)
                if c == "\\" and quote != "`" and i + 1 < n:
                    out.append(text[i + 1])
                    i += 2
                    continue
                i += 1
                if c == quote:
                    break
            continue
        out.append(ch)
        i += 1
    return "".join(out)


def _tokenize_go(text):
    """按 Go 词法规则剥离注释并提取标识符、字符串（含反引号）与关键标点。"""
    tokens = []
    i = 0
    n = len(text)
    while i < n:
        ch = text[i]
        nxt = text[i + 1] if i + 1 < n else ""
        if ch in " \t\r\n":
            i += 1
            continue
        if ch == "/" and nxt == "/":
            i += 2
            while i < n and text[i] != "\n":
                i += 1
            continue
        if ch == "/" and nxt == "*":
            i += 2
            while i < n:
                if text[i] == "*" and i + 1 < n and text[i + 1] == "/":
                    i += 2
                    break
                i += 1
            continue
        if ch == '"':
            i += 1
            chars = []
            while i < n:
                c = text[i]
                if c == "\\" and i + 1 < n:
                    chars.append(text[i + 1])
                    i += 2
                    continue
                i += 1
                if c == '"':
                    break
                chars.append(c)
            tokens.append(("STRING", "".join(chars)))
            continue
        if ch == "`":
            i += 1
            start = i
            while i < n and text[i] != "`":
                i += 1
            tokens.append(("STRING", text[start:i]))
            if i < n:
                i += 1
            continue
        if ch == "'":
            i += 1
            while i < n:
                c = text[i]
                if c == "\\" and i + 1 < n:
                    i += 2
                    continue
                i += 1
                if c == "'":
                    break
            tokens.append(("RUNE", ""))
            continue
        if ch.isalpha() or ch == "_":
            start = i
            i += 1
            while i < n and (text[i].isalnum() or text[i] == "_"):
                i += 1
            tokens.append(("IDENT", text[start:i]))
            continue
        tokens.append(("PUNCT", ch))
        i += 1
    return tokens


def _go_imports(tokens):
    paths = []
    i = 0
    n = len(tokens)
    while i < n:
        kind, val = tokens[i]
        if kind == "IDENT" and val == "import":
            i += 1
            if i < n and tokens[i] == ("PUNCT", "("):
                i += 1
                while i < n and tokens[i] != ("PUNCT", ")"):
                    if tokens[i][0] == "STRING":
                        paths.append(tokens[i][1])
                    i += 1
                if i < n:
                    i += 1
            else:
                if i < n and (tokens[i][0] == "IDENT" or tokens[i] == ("PUNCT", ".")):
                    i += 1
                if i < n and tokens[i][0] == "STRING":
                    paths.append(tokens[i][1])
                    i += 1
            continue
        i += 1
    return paths


def _is_commercial_go_pkg(pkg):
    parts = [p for p in pkg.split("/") if p]
    return "commercial" in parts


def _go_entry_is_nil_only(tokens):
    """server/entry.go 去注释后仅允许 package main、只读字符串常量与单语句 func main() { startServer(nil) }。"""
    if len(tokens) < 2 or tokens[:2] != [("IDENT", "package"), ("IDENT", "main")]:
        return False
    main_sig = [("IDENT", "func"), ("IDENT", "main"), ("PUNCT", "("), ("PUNCT", ")"), ("PUNCT", "{")]
    main_body = [("IDENT", "startServer"), ("PUNCT", "("), ("IDENT", "nil"), ("PUNCT", ")")]
    i = 2
    n = len(tokens)
    seen_main = 0
    while i < n:
        if tokens[i] == ("PUNCT", ";"):
            i += 1
            continue
        if (
            i + 3 < n
            and tokens[i] == ("IDENT", "const")
            and tokens[i + 1][0] == "IDENT"
            and tokens[i + 1][1] != "nil"
            and tokens[i + 2] == ("PUNCT", "=")
            and tokens[i + 3][0] == "STRING"
        ):
            i += 4
            continue
        if tokens[i : i + len(main_sig)] == main_sig:
            i += len(main_sig)
            if tokens[i : i + len(main_body)] != main_body:
                return False
            i += len(main_body)
            while i < n and tokens[i] == ("PUNCT", ";"):
                i += 1
            if i >= n or tokens[i] != ("PUNCT", "}"):
                return False
            i += 1
            seen_main += 1
            continue
        return False
    return seen_main == 1


def _has_complete_single_line_decl(code_text, full_re, next_stmt_re):
    match = full_re.search(code_text)
    if not match:
        return False
    for line in code_text[match.end() :].splitlines():
        stripped = line.strip()
        if not stripped:
            continue
        return bool(next_stmt_re.match(stripped))
    return True


def _python_has_commercial_import(text):
    try:
        tree = ast.parse(text)
    except SyntaxError:
        stripped = "\n".join(line.split("#", 1)[0] for line in text.splitlines())
        return bool(
            re.search(r"\bfrom\s+commercial(?:\.|\s+import)", stripped)
            or re.search(r"\bimport\s+[^;\n]*\bcommercial\b", stripped)
        )
    for node in ast.walk(tree):
        if isinstance(node, ast.Import):
            for alias in node.names:
                if alias.name == "commercial" or alias.name.startswith("commercial."):
                    return True
        elif isinstance(node, ast.ImportFrom):
            mod = node.module or ""
            if mod == "commercial" or mod.startswith("commercial."):
                return True
        elif isinstance(node, ast.Call):
            fn = node.func
            is_dyn = (
                (isinstance(fn, ast.Name) and fn.id in {"__import__", "import_module"})
                or (isinstance(fn, ast.Attribute) and fn.attr == "import_module")
            )
            if not is_dyn:
                continue
            target_node = node.args[0] if node.args else next(
                (kw.value for kw in node.keywords if kw.arg == "name"), None
            )
            if isinstance(target_node, ast.Constant) and isinstance(target_node.value, str):
                target = target_node.value
                if target == "commercial" or target.startswith("commercial."):
                    return True
    return False


def _iter_git_entries(root):
    res = subprocess.run(
        ["git", "-C", str(root), "ls-files", "-s", "-z"],
        check=True,
        capture_output=True,
    )
    entries = []
    seen = set()
    for raw in res.stdout.split(b"\x00"):
        if not raw:
            continue
        meta, _, path_bytes = raw.partition(b"\t")
        mode = meta.decode("ascii").split(" ", 1)[0]
        rel = path_bytes.decode("utf-8", errors="surrogateescape")
        entries.append((mode, rel))
        seen.add(rel)

    untracked = subprocess.run(
        ["git", "-C", str(root), "ls-files", "--others", "--exclude-standard", "-z"],
        check=True,
        capture_output=True,
    )
    for raw in untracked.stdout.split(b"\x00"):
        if not raw:
            continue
        rel = raw.decode("utf-8", errors="surrogateescape")
        if rel in seen:
            continue
        full = root / rel
        mode = "120000" if full.is_symlink() else "100644"
        entries.append((mode, rel))
    return entries


def _iter_fs_entries(root):
    entries = []
    for dirpath, dirnames, filenames in os.walk(root, followlinks=False):
        dirnames[:] = sorted(d for d in dirnames if d != ".git")
        base = Path(dirpath)
        for name in list(dirnames):
            full = base / name
            if full.is_symlink():
                entries.append(("120000", full.relative_to(root).as_posix()))
                dirnames.remove(name)
        for name in sorted(filenames):
            full = base / name
            mode = "120000" if full.is_symlink() else "100644"
            entries.append((mode, full.relative_to(root).as_posix()))
    return entries


def _has_git_head(root):
    res = subprocess.run(
        ["git", "-C", str(root), "rev-parse", "--verify", "-q", "HEAD"],
        capture_output=True,
    )
    return res.returncode == 0


def _run_diff_name_status(root, *extra_args):
    errors = []
    res = subprocess.run(
        ["git", "-C", str(root), "diff", "--name-status", "-M", "-z", *extra_args],
        check=True,
        capture_output=True,
    )
    tokens = [t.decode("utf-8", errors="surrogateescape") for t in res.stdout.split(b"\x00") if t]
    i = 0
    while i < len(tokens):
        status = tokens[i]
        i += 1
        if status.startswith(("R", "C")):
            if i + 1 >= len(tokens):
                break
            old_path, new_path = tokens[i], tokens[i + 1]
            i += 2
            for candidate in (old_path, new_path):
                if is_forbidden_path(candidate):
                    errors.append(f"变更改名/复制触及商业禁区：{old_path} -> {new_path}")
                    break
        else:
            if i >= len(tokens):
                break
            path = tokens[i]
            i += 1
            if is_forbidden_path(path):
                errors.append(f"变更触及商业禁区：{path}")
    return errors


def _check_diff_renames(root, diff_base):
    found = []
    if diff_base is not None:
        found.extend(_run_diff_name_status(root, diff_base))
        found.extend(_run_diff_name_status(root, "--cached", diff_base))
    elif _has_git_head(root):
        found.extend(_run_diff_name_status(root, "HEAD"))
        found.extend(_run_diff_name_status(root, "--cached", "HEAD"))
        found.extend(_run_diff_name_status(root))
    return list(dict.fromkeys(found))


def check_content(rel_path, text, deny_domains=()):
    errors = []
    if deny_domains:
        lower_text = text.lower()
        for domain in deny_domains:
            if domain in lower_text:
                errors.append(f"{rel_path}: 命中外部拒绝域名清单条目")
                break

    if rel_path in SELF_PATHS:
        return errors
    suffix = Path(rel_path).suffix.lower()

    if rel_path.startswith("tests/real-qa/e2e/") and suffix == ".py":
        for match in EMAIL_DOMAIN_RE.finditer(text):
            domain = match.group(1)
            if not is_reserved_test_domain(domain):
                errors.append(f"{rel_path}: 隔离测试仅允许使用 RFC 保留测试域名，发现非保留域名 @{domain}")

    if suffix not in SOURCE_SUFFIXES:
        return errors

    code_text = text
    if suffix == ".go":
        tokens = _tokenize_go(text)
        if any(_is_commercial_go_pkg(pkg) for pkg in _go_imports(tokens)):
            errors.append(f"{rel_path}: 禁止在开源源码中引入 commercial Go 包")
        if rel_path == "server/entry.go" and not _go_entry_is_nil_only(tokens):
            errors.append("server/entry.go: 开源入口必须保持 startServer(nil)，不得接入商业用量或采集回调")
        code_text = _strip_c_comments(text, allow_backtick=True)
    elif suffix in {".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"}:
        code_text = _strip_c_comments(text, allow_backtick=True)
        if JS_COMMERCIAL_IMPORT.search(code_text):
            errors.append(f"{rel_path}: 禁止在开源源码中引入 commercial 模块")
    elif suffix == ".py":
        if _python_has_commercial_import(text):
            errors.append(f"{rel_path}: 禁止在开源脚本中引入 commercial Python 模块")
    elif suffix in {".kt", ".kts", ".swift"}:
        code_text = _strip_c_comments(text, nested_block=True)

    if rel_path == "apps/mobile/android/app/edition/main/AppEdition.kt":
        sub_decls = KT_SUBSCRIPTION_DECL.findall(code_text)
        subs_decls = KT_SUBSCRIPTIONS_DECL.findall(code_text)
        if (
            len(sub_decls) != 1
            or not _has_complete_single_line_decl(code_text, KT_SUBSCRIPTION_NULL, KT_NEXT_STMT_RE)
            or len(subs_decls) != 1
            or not _has_complete_single_line_decl(code_text, KT_SUBSCRIPTIONS_EMPTY, KT_NEXT_STMT_RE)
        ):
            errors.append(f"{rel_path}: Android 开源入口必须保持空订阅槽位")

    if rel_path == "apps/mobile/ios/Application/AppEdition.swift":
        sub_decls = SWIFT_SUBSCRIPTION_DECL.findall(code_text)
        subs_decls = SWIFT_SUBSCRIPTIONS_DECL.findall(code_text)
        if (
            len(sub_decls) != 1
            or not SWIFT_SUBSCRIPTION_NIL.search(code_text)
            or len(subs_decls) != 1
            or not _has_complete_single_line_decl(code_text, SWIFT_SUBSCRIPTIONS_EMPTY, SWIFT_NEXT_STMT_RE)
        ):
            errors.append(f"{rel_path}: iOS 开源入口必须保持空订阅槽位")

    for label, pattern in COMMERCIAL_WIRING_PATTERNS:
        if pattern.search(code_text):
            errors.append(f"{rel_path}: 命中{label}")

    for label, pattern in SECRET_TOKEN_PATTERNS:
        if pattern.search(text):
            errors.append(f"{rel_path}: 命中{label}")

    return errors


def check(root, diff_base=None, deny_domains=()):
    root = Path(root).resolve()
    errors = []
    use_git = (root / ".git").exists()
    entries = _iter_git_entries(root) if use_git else _iter_fs_entries(root)

    seen_files = set()
    for mode, rel in entries:
        full = root / rel
        if mode == "120000" or full.is_symlink():
            errors.append(f"{rel}: 禁止在开源仓引入符号链接")
            continue
        if mode == "160000":
            errors.append(f"{rel}: 禁止在开源仓引入 Git 子模块")
            continue
        if is_forbidden_path(rel):
            errors.append(f"{rel}: 命中商业专属禁区路径")
            continue
        if not full.is_file():
            continue
        seen_files.add(rel)
        try:
            raw = full.read_bytes()
        except OSError:
            continue
        if b"\x00" in raw[:8192]:
            continue
        try:
            text = raw.decode("utf-8")
        except UnicodeDecodeError:
            continue
        errors.extend(check_content(rel, text, deny_domains=deny_domains))

    for anchor in REQUIRED_OSS_ANCHORS:
        if anchor not in seen_files:
            errors.append(f"{anchor}: 开源必需入口文件缺失，禁止删除或改名绕过边界门禁")

    if use_git:
        errors.extend(_check_diff_renames(root, diff_base))

    return errors


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dir", type=Path, default=Path.cwd(), help="仓库根目录，默认当前目录")
    parser.add_argument("--diff-base", default=None, help="可选基线提交，额外校验改名两端边界")
    parser.add_argument("--deny-domains-file", type=Path, default=None, help="可选外部域名拒绝列表文件")
    args = parser.parse_args(argv)
    deny_domains = load_deny_domains(args.deny_domains_file)
    errors = check(args.dir, diff_base=args.diff_base, deny_domains=deny_domains)
    for error in errors:
        print(f"开源边界检查失败：{error}", file=sys.stderr)
    if errors:
        return 1
    print("开源边界检查通过。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
