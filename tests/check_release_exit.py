"""Release Exit Check: validate API selections and Go test names offline, not test results."""
from functools import lru_cache
from pathlib import Path
import re
import shlex

from api import runner

ROOT = Path(__file__).resolve().parents[1]


@lru_cache(None)
def tests(package):
    folder = ROOT / package.removesuffix("/...")
    pattern = "**/*_test.go" if package.endswith("/...") else "*_test.go"
    return {name for path in folder.glob(pattern)
            for name in re.findall(r"(?m)^func (Test\w+)\(", path.read_text())}


def check_go(args):
    packages = [arg for arg in args if arg.startswith("./")]
    names = set().union(*(tests(pkg) for pkg in packages))
    pattern = args[args.index("-run") + 1]
    # The index uses a literal prefix with at most one group of alternatives.
    # Check each independently: one matching sibling can mask a retired test.
    group = re.fullmatch(r"(\^?Test\w*)\(([^()]+)\)(\$?)", pattern)
    if not group and ("(" in pattern or ")" in pattern):
        raise ValueError("请拆分复杂 Go 选择器")
    branches = pattern.split("|") if not group else [
        group[1] + part + group[3] for part in group[2].split("|")]
    for branch in branches:
        if not branch or not any(map(re.compile(branch).search, names)):
            raise ValueError(f"Go 零命中：{packages} {branch}")


def main():
    _, cases = runner.select(["--list"])
    api = go = 0
    docs = ["TESTING.md", "tests/SELECTORS.md", "tests/api/README.md"]
    if (ROOT / "commercial/TESTING.md").is_file():
        docs.append("commercial/TESTING.md")
    for doc in docs:
        for n, line in enumerate((ROOT / doc).read_text().splitlines(), 1):
            for part in line.replace("\\|", "|").split("`"):
                try:
                    if "--case" in part:
                        mode, *args = shlex.split(re.sub(r"^.*tests/run\.py ", "", part))
                        if mode == "api-read":
                            args.append("--dev-read")
                        elif mode != "api":
                            raise ValueError("未知 API 入口")
                        runner.select(args)
                        api += 1
                    if "go test " in part and " -run" in part:
                        check_go(shlex.split(part.split("go test ", 1)[1].replace("-run=", "-run ")))
                        go += 1
                except (ValueError, IndexError, re.error, SystemExit) as exc:
                    raise SystemExit(f"FAIL {doc}:{n}: {part} ({exc})") from None
    if not api or not go:
        raise SystemExit("FAIL: empty Release Exit Check index")
    print(f"PASS: {len(cases)} registered cases, {api} API examples, {go} Go selectors (source only)")


if __name__ == "__main__":
    main()
