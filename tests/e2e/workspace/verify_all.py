#!/usr/bin/env python3
"""Run API verification in one process, sharing the local administrator session.

Use an isolated stack with a configured external CLI.
"""
import runpy
import argparse
import sys
from pathlib import Path

TESTS = Path(__file__).resolve().parents[2]

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--browser",action="store_true",help="also exercise browser flows; start preview and remote Vite servers first")
    parser.add_argument("--browser-only",action="store_true",help="run only browser flows")
    args=parser.parse_args()
    scripts=[] if args.browser_only else [
        "api/quota/verify_quota_registration.py", "e2e/workspace/verify.py", "api/chat/verify_sessions.py",
        "api/devices/verify_nodes.py", "api/notifications/verify_notifications.py",
        "api/auth/verify_refresh.py", "api/notifications/verify_browser_presence.py",
    ]
    if args.browser or args.browser_only:
        if args.browser_only:
            scripts.append("api/devices/verify_nodes.py")
        scripts += ["ui/projects/verify_quota_browser.py", "ui/projects/verify_projects_browser.py",
                    "ui/notifications/verify_notifications_browser.py"]
    for script in scripts:
        print("=== "+script,flush=True)
        sys.argv = [str(TESTS / script)]
        if script == "api/devices/verify_nodes.py" and (args.browser or args.browser_only):
            sys.argv += [sys.executable, str(TESTS / "ui/devices/verify_nodes_browser.py")]
        runpy.run_path(sys.argv[0], run_name="__main__")

if __name__=="__main__":
    main()
