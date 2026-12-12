#!/usr/bin/env python3
"""Run API verification in one process, sharing the local administrator session.

Use an isolated stack for the Pi fixtures, which temporarily modify its own
test model catalog. Do not run fixture tests on an operator's model catalog.
"""
import runpy
import argparse
import sys
from pathlib import Path

HERE=Path(__file__).resolve().parent

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--browser",action="store_true",help="also exercise browser flows; start preview and remote Vite servers first")
    parser.add_argument("--browser-only",action="store_true",help="run only browser flows")
    args=parser.parse_args()
    scripts=[] if args.browser_only else [
        "verify_quota_registration.py","verify.py","verify_sessions.py",
        "verify_pi.py","verify_nodes.py","verify_notifications.py","verify_refresh.py","verify_browser_presence.py",
    ]
    if args.browser or args.browser_only:
        if args.browser_only:
            scripts.append("verify_nodes.py")
        scripts += ["verify_quota_browser.py","verify_projects_browser.py","verify_notifications_browser.py"]
    for script in scripts:
        print("=== "+script,flush=True)
        sys.argv=[str(HERE/script)]
        if script=="verify_nodes.py" and (args.browser or args.browser_only):
            sys.argv += [sys.executable,str(HERE/"verify_nodes_browser.py")]
        runpy.run_path(str(HERE/script),run_name="__main__")

if __name__=="__main__":
    main()
