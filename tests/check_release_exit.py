"""Release Exit Check: validate API selections and Go test names offline, not test results."""
from functools import lru_cache
from pathlib import Path
import re
import shlex

from shared import api_runner as runner

TESTS = Path(__file__).resolve().parent
ROOT = TESTS.parent


@lru_cache(None)
def tests(package):
    folder = ROOT / package.removesuffix("/...")
    pattern = "**/*_test.go" if package.endswith("/...") else "*_test.go"
    return {name for path in folder.glob(pattern)
            for name in re.findall(r"(?m)^func ((?:Test|Benchmark)\w+)\(", path.read_text())}


def check_go(args):
    packages = [arg for arg in args if arg.startswith("./")]
    names = set().union(*(tests(pkg) for pkg in packages))
    for flag, kind in (("-run", "Test"), ("-bench", "Benchmark")):
        if flag not in args:
            continue
        pattern = args[args.index(flag) + 1]
        if flag == "-run" and pattern == "^$" and "-bench" in args:
            continue
        check_pattern(packages, pattern, {name for name in names if name.startswith(kind)})


def check_pattern(packages, pattern, names):
    # The index uses a literal prefix with at most one group of alternatives.
    # Check each independently: one matching sibling can mask a retired test.
    group = re.fullmatch(r"(\^?(?:Test|Benchmark)\w*)\(([^()]+)\)(\$?)", pattern)
    if not group and ("(" in pattern or ")" in pattern):
        raise ValueError("请拆分复杂 Go 选择器")
    branches = pattern.split("|") if not group else [
        group[1] + part + group[3] for part in group[2].split("|")]
    for branch in branches:
        if not branch or not any(map(re.compile(branch).search, names)):
            raise ValueError(f"Go 零命中：{packages} {branch}")


def collect_docs():
    docs = [ROOT / "TESTING.md", TESTS / "index.md", TESTS / "shared/environment.md", TESTS / "shared/api.md"]
    docs.extend(sorted((TESTS / "environments").glob("*.md")))
    for module in sorted(TESTS.iterdir()):
        if module.name.startswith(".") or module.name in {"shared", "fixtures", "environments"} or not module.is_dir():
            continue
        for candidate in (module / "index.md", module / "checklist.md"):
            if candidate.is_file():
                docs.append(candidate)
        docs.extend(sorted((module / "checklists").glob("*.md")))
    if (ROOT / "commercial/TESTING.md").is_file():
        docs.append(ROOT / "commercial/TESTING.md")
        for folder in (ROOT / "commercial/tests").iterdir():
            if not folder.name.startswith(".") and folder.is_dir():
                docs.extend(folder.glob("*.md"))
    return [doc for doc in docs if doc.is_file()]


def main():
    _, cases = runner.select(["--list"])
    native = set().union(*(tests(pkg) for pkg in ("./server/...", "./node-runner/...", "./packages/...",
                                                  "./commercial/cmd/...", "./commercial/host", "./commercial/services", "./commercial/integration",
                                                  "./commercial/native", "./commercial/release-platform/...")))
    api = go = 0
    for doc in collect_docs():
        rel = doc.relative_to(ROOT).as_posix()
        for n, line in enumerate(doc.read_text(encoding="utf-8").splitlines(), 1):
            for part in line.replace("\\|", "|").split("`"):
                try:
                    if ("--case" in part or "--suite" in part) and "tests/run.py " in part:
                        mode, *args = shlex.split(part.split("tests/run.py ", 1)[1])
                        if mode == "api-read":
                            args.append("--dev-read")
                        elif mode != "api":
                            raise ValueError("未知 API 入口")
                        runner.select(args)
                        api += 1
                    if re.fullmatch(r"Test[A-Z0-9]\w+", part) and part not in native:
                        raise ValueError("Go 选择器零命中")
                    if "go test " in part and re.search(r" -(?:run|bench)(?:[ =]|$)", part):
                        check_go(shlex.split(part.split("go test ", 1)[1].replace("-run=", "-run ").replace("-bench=", "-bench ")))
                        go += 1
                except (ValueError, IndexError, re.error, SystemExit) as exc:
                    raise SystemExit(f"FAIL {rel}:{n}: {part} ({exc})") from None
    if not api or not go:
        raise SystemExit("FAIL: empty Release Exit Check index")
    print(f"PASS: {len(cases)} registered cases, {api} API examples, {go} Go selectors (source only)")


if __name__ == "__main__":
    main()
