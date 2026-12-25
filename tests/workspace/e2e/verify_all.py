#!/usr/bin/env python3
"""Run API verification in one process, sharing the local administrator session.

Use an isolated stack with a configured external CLI.
"""
import argparse
import runpy
import sys
from pathlib import Path

TESTS = Path(__file__).resolve().parents[2]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--browser", action="store_true", help="also exercise browser flows; start preview and remote Vite servers first")
    parser.add_argument("--browser-only", action="store_true", help="run only browser flows")
    args = parser.parse_args()
    scripts = [] if args.browser_only else [
        "operations/api/verify_quota_registration.py", "workspace/e2e/verify.py", "chat/api/verify_sessions.py",
        "devices/api/verify_nodes.py", "workspace/api/verify_notifications.py",
        "auth/api/verify_refresh.py", "workspace/api/verify_browser_presence.py",
    ]
    if args.browser or args.browser_only:
        if args.browser_only:
            scripts.append("devices/api/verify_nodes.py")
        scripts += ["operations/ui/verify_quota_browser.py", "tasks/ui/verify_tasks_browser.py",
                    "workspace/ui/verify_notifications_browser.py"]
    for script in scripts:
        print("=== " + script, flush=True)
        sys.argv = [str(TESTS / script)]
        if script == "devices/api/verify_nodes.py" and (args.browser or args.browser_only):
            sys.argv += [sys.executable, str(TESTS / "devices/ui/verify_nodes_browser.py")]
        runpy.run_path(sys.argv[0], run_name="__main__")


if __name__ == "__main__":
    main()
