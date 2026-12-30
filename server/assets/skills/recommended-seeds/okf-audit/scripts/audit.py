#!/usr/bin/env python3
"""Heuristic quality & consistency auditor for OKF v0.3 documentation bundles.

Checks signals that structural validators cannot catch:
  - Q101: Historical/process comparison noise ("以前/本次重构/替代旧版/兼容旧版...")
  - Q102: One-off acceptance diary / progress-report phrasing in concept body
  - Q103: Potential unnecessary negative phrasing (review whether redline or noise)
  - Q201: Index summary drift or unlisted concept files in directory index.md
  - Q202: Overly long non-code concept body (candidate for tightening/splitting)
  - Q203: Missing description or unreferenced sources in concept body
  - Q204: Repository README missing link/reference to OKF bundle (when --repo-root given)

Usage:
    audit.py BUNDLE_ROOT [--repo-root DIR] [--json] [--strict]

Exit status:
    0  No blocking issues (or non-strict mode)
    1  Strict mode with HIGH or MEDIUM findings
    2  Usage or path error
"""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
import urllib.parse
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Any

try:
    import yaml  # type: ignore
except ImportError:
    yaml = None


@dataclass
class Finding:
    code: str
    severity: str  # high | medium | low
    path: str
    line: int | None
    message: str
    excerpt: str = ""


# Patterns tuned for Chinese/bilingual engineering docs.
PROCESS_NOISE_PATTERNS: list[tuple[re.Pattern[str], str]] = [
    (re.compile(r"(以前|此前|早期版本|原方案|旧方案|旧架构|上一版|相比旧版|旧版本中|旧版本已)"), "疑似历史演进对比表述"),
    (re.compile(r"(本次重构|本次改动|本次修改|本次更新|本次上线|本次交付|本次迁移)"), "疑似阶段性提交/重构口吻"),
    (re.compile(r"(已彻底移除|已移除旧|已废弃旧|替代旧版|兼容旧版|兼容未返回.{0,12}旧)"), "疑似旧版过渡/清理过程描述"),
    (re.compile(r"(从.{1,14}改为|原先.{1,18}现改为|不再沿用旧)"), "疑似“以前怎样/现在怎样”过程噪音"),
]

DIARY_PATTERNS: list[tuple[re.Pattern[str], str]] = [
    (re.compile(r"20\d{2}-\d{2}-\d{2}.{0,24}(验收|测试通过|部署完成|已上线|全绿|修复|合入)"), "疑似一次性日期验收流水账"),
    (re.compile(r"(全部通过|测试全绿|0\s*errors|零控制台错误|已于.{0,14}完成|剩余待办|待负责人确认)"), "疑似一次性验收/汇报口吻"),
]

NEGATIVE_NOISE_PATTERNS: list[tuple[re.Pattern[str], str]] = [
    (re.compile(r"(不再支持|不再提供|不再使用|不再保留|已取消支持)"), "否定式表述（若非核心红线建议删去或改正向描述）"),
]

REDLINE_ALLOW_HINTS = re.compile(
    r"(红线|严禁|禁止|不得|安全|凭据|密钥|密码|令牌|隔离|保护|不可删除|不可绕过|不走本地|不跨环境|不写死|不创建\s*PR|只读|权限|数据卷|down\s+-v)"
)

INDEX_ITEM_RE = re.compile(r"^\s*[-*]\s+\[([^\]]+)\]\(([^)]+)\)\s*(?:[-—–:]\s*(.+))?$")
FOOTNOTE_REF_RE = re.compile(r"\[\^([^\]]+)\](?!:)")


def parse_frontmatter(text: str) -> tuple[dict[str, Any] | None, str, int]:
    """Return (frontmatter_dict_or_None, body_text, body_start_line_1based)."""
    lines = text.splitlines()
    if not lines or lines[0].strip() != "---":
        return None, text, 1

    end_idx = None
    for i in range(1, len(lines)):
        if lines[i].strip() == "---":
            end_idx = i
            break
    if end_idx is None:
        return None, text, 1

    fm_raw = "\n".join(lines[1:end_idx])
    body = "\n".join(lines[end_idx + 1 :])
    body_start = end_idx + 2

    if yaml is not None:
        try:
            parsed = yaml.safe_load(fm_raw)
            if isinstance(parsed, dict):
                return parsed, body, body_start
        except Exception:
            pass

    # Stdlib fallback parser for common top-level scalar fields & sources[].id
    data: dict[str, Any] = {}
    sources: list[dict[str, str]] = []
    in_sources = False
    for raw_line in lines[1:end_idx]:
        if not raw_line.strip() or raw_line.lstrip().startswith("#"):
            continue
        if not raw_line.startswith(" ") and ":" in raw_line:
            in_sources = False
            key, val = raw_line.split(":", 1)
            key = key.strip()
            val = val.strip()
            if key == "sources":
                in_sources = True
                continue
            if len(val) >= 2 and ((val[0] == '"' and val[-1] == '"') or (val[0] == "'" and val[-1] == "'")):
                val = val[1:-1]
            data[key] = val
        elif in_sources:
            m = re.match(r"^\s*-\s*id\s*:\s*['\"]?([^'\"\s]+)['\"]?", raw_line)
            if m:
                sources.append({"id": m.group(1)})
    if sources:
        data["sources"] = sources
    return data, body, body_start


def iter_non_code_lines(body: str, start_line: int) -> list[tuple[int, str]]:
    """Yield (1-based line_no, text) skipping fenced code blocks."""
    result: list[tuple[int, str]] = []
    in_fence = False
    fence_char = ""
    for offset, line in enumerate(body.splitlines()):
        stripped = line.lstrip()
        if not in_fence and (stripped.startswith("```") or stripped.startswith("~~~")):
            in_fence = True
            fence_char = stripped[:3]
            continue
        if in_fence:
            if stripped.startswith(fence_char):
                in_fence = False
                fence_char = ""
            continue
        result.append((start_line + offset, line))
    return result


def rel_display(path: Path, base: Path) -> str:
    try:
        return str(path.relative_to(base))
    except ValueError:
        return str(path)


def audit_markdown_text(
    path: Path,
    base: Path,
    is_concept: bool,
    fm: dict[str, Any] | None,
    body: str,
    body_start: int,
    findings: list[Finding],
) -> None:
    rel = rel_display(path, base)
    non_code = iter_non_code_lines(body, body_start)
    status = str((fm or {}).get("status", "stable")).strip().lower()

    # Check Q101, Q102, Q103 on non-code lines
    seen_q101 = 0
    seen_q102 = 0
    seen_q103 = 0

    for line_no, line in non_code:
        stripped = line.strip()
        if not stripped or stripped.startswith("[^"):
            continue

        # Q101: Process/history noise (skip explicit deprecated supersession notes)
        if status != "deprecated" and seen_q101 < 6:
            for pat, label in PROCESS_NOISE_PATTERNS:
                if pat.search(stripped):
                    findings.append(
                        Finding(
                            code="Q101",
                            severity="medium",
                            path=rel,
                            line=line_no,
                            message=f"{label}，建议改写为当前能力与目标的正向说明",
                            excerpt=stripped[:120],
                        )
                    )
                    seen_q101 += 1
                    break

        # Q102: One-off acceptance diary phrasing
        if seen_q102 < 5:
            for pat, label in DIARY_PATTERNS:
                if pat.search(stripped):
                    findings.append(
                        Finding(
                            code="Q102",
                            severity="medium",
                            path=rel,
                            line=line_no,
                            message=f"{label}，阶段记录应归入 log.md，正文保留持久架构/运维说明",
                            excerpt=stripped[:120],
                        )
                    )
                    seen_q102 += 1
                    break

        # Q103: Negative phrasing that may not be a real redline
        if seen_q103 < 4 and not REDLINE_ALLOW_HINTS.search(stripped):
            for pat, label in NEGATIVE_NOISE_PATTERNS:
                if pat.search(stripped):
                    findings.append(
                        Finding(
                            code="Q103",
                            severity="low",
                            path=rel,
                            line=line_no,
                            message=label,
                            excerpt=stripped[:120],
                        )
                    )
                    seen_q103 += 1
                    break

    if not is_concept:
        return

    # Q202: Length check (non-empty, non-code lines)
    substantive_lines = [l for _, l in non_code if l.strip()]
    if len(substantive_lines) > 220:
        findings.append(
            Finding(
                code="Q202",
                severity="low",
                path=rel,
                line=None,
                message=f"概念正文非代码行数较多（{len(substantive_lines)} 行），建议检查是否可精简或按概念拆分",
            )
        )

    # Q203: Missing description or unbound sources
    fm_dict = fm or {}
    desc = str(fm_dict.get("description") or "").strip()
    if not desc:
        findings.append(
            Finding(
                code="Q203",
                severity="medium",
                path=rel,
                line=1,
                message="概念文档缺少 Frontmatter `description` 一句话简介",
            )
        )

    sources = fm_dict.get("sources")
    if isinstance(sources, list) and sources:
        refs = set(FOOTNOTE_REF_RE.findall(body))
        source_ids = [
            str(item.get("id")).strip()
            for item in sources
            if isinstance(item, dict) and item.get("id")
        ]
        if source_ids and not any(sid in refs for sid in source_ids):
            findings.append(
                Finding(
                    code="Q203",
                    severity="medium",
                    path=rel,
                    line=None,
                    message="Frontmatter 声明了 `sources`，但正文未使用 `[^id]` 脚注绑定关键论断",
                )
            )


def normalize_summary(text: str) -> str:
    return re.sub(r"\s+", " ", text.strip()).rstrip("。.!！")


def audit_indexes(
    bundle_root: Path,
    concepts: dict[Path, dict[str, Any]],
    findings: list[Finding],
) -> None:
    """Check each directory's index.md against concept files and their descriptions."""
    dirs_with_concepts: dict[Path, list[Path]] = {}
    for concept_path in concepts:
        dirs_with_concepts.setdefault(concept_path.parent, []).append(concept_path)

    for directory, concept_files in sorted(dirs_with_concepts.items()):
        index_path = directory / "index.md"
        if not index_path.exists():
            findings.append(
                Finding(
                    code="Q201",
                    severity="medium",
                    path=rel_display(directory, bundle_root),
                    line=None,
                    message="包含概念文档的目录缺少 `index.md` 导航索引",
                )
            )
            continue

        index_text = index_path.read_text(encoding="utf-8", errors="replace")
        _, idx_body, idx_start = parse_frontmatter(index_text)
        linked_targets: dict[Path, tuple[int, str]] = {}

        for line_no, line in iter_non_code_lines(idx_body, idx_start):
            m = INDEX_ITEM_RE.match(line)
            if not m:
                continue
            raw_target = urllib.parse.unquote(m.group(2).split("#", 1)[0].strip())
            if raw_target.startswith(("http://", "https://", "mailto:")):
                continue
            target_path = (directory / raw_target).resolve()
            summary = (m.group(3) or "").strip()
            linked_targets[target_path] = (line_no, summary)

            if target_path in concepts:
                concept_desc = str(concepts[target_path].get("description") or "").strip()
                if concept_desc and summary:
                    if normalize_summary(summary) != normalize_summary(concept_desc):
                        findings.append(
                            Finding(
                                code="Q201",
                                severity="medium",
                                path=rel_display(index_path, bundle_root),
                                line=line_no,
                                message=(
                                    f"索引简介与目标概念 `description` 不一致："
                                    f"索引为「{summary}」，目标为「{concept_desc}」"
                                ),
                            )
                        )

        for concept_path in sorted(concept_files):
            if concept_path.resolve() not in linked_targets:
                findings.append(
                    Finding(
                        code="Q201",
                        severity="high",
                        path=rel_display(index_path, bundle_root),
                        line=None,
                        message=f"同级概念文档未收录在 `index.md`：{concept_path.name}",
                    )
                )

    # Also check root index.md description drift for nested concept links
    root_index = bundle_root / "index.md"
    if root_index.exists():
        root_text = root_index.read_text(encoding="utf-8", errors="replace")
        _, root_body, root_start = parse_frontmatter(root_text)
        for line_no, line in iter_non_code_lines(root_body, root_start):
            m = INDEX_ITEM_RE.match(line)
            if not m:
                continue
            raw_target = urllib.parse.unquote(m.group(2).split("#", 1)[0].strip())
            if raw_target.startswith(("http://", "https://", "mailto:")):
                continue
            target_path = (bundle_root / raw_target).resolve()
            summary = (m.group(3) or "").strip()
            if target_path in concepts and target_path.parent != bundle_root:
                concept_desc = str(concepts[target_path].get("description") or "").strip()
                if concept_desc and summary and normalize_summary(summary) != normalize_summary(concept_desc):
                    findings.append(
                        Finding(
                            code="Q201",
                            severity="medium",
                            path=rel_display(root_index, bundle_root),
                            line=line_no,
                            message=(
                                f"根索引简介与目标概念 `description` 不一致（{raw_target}）："
                                f"索引为「{summary}」，目标为「{concept_desc}」"
                            ),
                        )
                    )


def audit_repo_readmes(bundle_root: Path, repo_root: Path, findings: list[Finding]) -> None:
    root_readme = repo_root / "README.md"
    if root_readme.exists():
        text = root_readme.read_text(encoding="utf-8", errors="replace")
        try:
            rel_bundle = bundle_root.resolve().relative_to(repo_root.resolve()).as_posix()
        except ValueError:
            rel_bundle = bundle_root.name
        if rel_bundle not in text and "okf" not in text.lower():
            findings.append(
                Finding(
                    code="Q204",
                    severity="low",
                    path="README.md",
                    line=None,
                    message=f"仓库根目录 README.md 未提及 OKF 知识包入口（{rel_bundle}）",
                )
            )
        audit_markdown_text(root_readme, repo_root, False, None, text, 1, findings)

    # Check common sub-project READMEs (apps/**/README.md, deploy/**/README.md, server/README.md)
    skip_dirs = {".git", "node_modules", ".next", "dist", "build", ".gradle", "DerivedData", "Pods"}
    for dirpath, dirnames, filenames in os.walk(repo_root):
        dirnames[:] = [d for d in dirnames if d not in skip_dirs and not d.startswith(".")]
        cur = Path(dirpath)
        if cur.resolve() == repo_root.resolve():
            continue
        if bundle_root.resolve() in cur.resolve().parents or cur.resolve() == bundle_root.resolve():
            continue
        for fname in filenames:
            if fname.lower() == "readme.md":
                p = cur / fname
                text = p.read_text(encoding="utf-8", errors="replace")
                audit_markdown_text(p, repo_root, False, None, text, 1, findings)


def run_audit(bundle_root: Path, repo_root: Path | None) -> tuple[int, list[Finding]]:
    findings: list[Finding] = []
    concepts: dict[Path, dict[str, Any]] = {}
    scanned_files = 0

    for dirpath, dirnames, filenames in os.walk(bundle_root):
        dirnames[:] = sorted(d for d in dirnames if not d.startswith("."))
        cur = Path(dirpath)
        for fname in sorted(filenames):
            if fname.startswith(".") or not fname.endswith(".md"):
                continue
            path = cur / fname
            scanned_files += 1
            if fname == "log.md":
                continue
            text = path.read_text(encoding="utf-8", errors="replace")
            fm, body, body_start = parse_frontmatter(text)
            is_concept = bool(fm and str(fm.get("type") or "").strip()) and fname != "index.md"
            if is_concept:
                concepts[path.resolve()] = fm or {}
            if fname != "index.md":
                audit_markdown_text(path, bundle_root, is_concept, fm, body, body_start, findings)

    audit_indexes(bundle_root, concepts, findings)

    if repo_root is not None:
        audit_repo_readmes(bundle_root, repo_root, findings)

    severity_rank = {"high": 0, "medium": 1, "low": 2}
    findings.sort(key=lambda f: (severity_rank.get(f.severity, 9), f.path, f.line or 0, f.code))
    return scanned_files, findings


def main() -> int:
    parser = argparse.ArgumentParser(
        description="Audit OKF v0.3 docs for quality, process noise, diary phrasing, and index drift."
    )
    parser.add_argument("bundle_root", help="Path to OKF bundle root (e.g. docs/okf)")
    parser.add_argument("--repo-root", help="Optional repository root to also audit README.md files")
    parser.add_argument("--json", action="store_true", help="Output structured JSON")
    parser.add_argument("--strict", action="store_true", help="Exit 1 if any HIGH or MEDIUM finding exists")
    args = parser.parse_args()

    bundle_root = Path(args.bundle_root).resolve()
    if not bundle_root.is_dir():
        print(f"error: bundle_root does not exist or is not a directory: {bundle_root}", file=sys.stderr)
        return 2

    repo_root = Path(args.repo_root).resolve() if args.repo_root else None
    if repo_root is not None and not repo_root.is_dir():
        print(f"error: repo_root does not exist or is not a directory: {repo_root}", file=sys.stderr)
        return 2

    scanned_files, findings = run_audit(bundle_root, repo_root)
    counts = {
        "high": sum(1 for f in findings if f.severity == "high"),
        "medium": sum(1 for f in findings if f.severity == "medium"),
        "low": sum(1 for f in findings if f.severity == "low"),
    }

    if args.json:
        print(
            json.dumps(
                {
                    "bundle_root": str(bundle_root),
                    "repo_root": str(repo_root) if repo_root else None,
                    "scanned_okf_files": scanned_files,
                    "summary": counts,
                    "findings": [asdict(f) for f in findings],
                },
                ensure_ascii=False,
                indent=2,
            )
        )
    else:
        print(
            f"OKF 质量初筛完成：检查 {scanned_files} 份知识包文件 — "
            f"HIGH {counts['high']} / MEDIUM {counts['medium']} / LOW {counts['low']}"
        )
        for f in findings:
            loc = f"{f.path}:{f.line}" if f.line else f.path
            print(f"[{f.severity.upper()}][{f.code}] {loc} - {f.message}")
            if f.excerpt:
                print(f"    > {f.excerpt}")

    if args.strict and (counts["high"] > 0 or counts["medium"] > 0):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
