"""Offline unit tests for scripts/check/check_public_boundary.py."""

import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest


def load_checker():
    path = Path(__file__).parent / "check" / "check_public_boundary.py"
    spec = importlib.util.spec_from_file_location("check_public_boundary", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class PublicBoundaryTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.checker = load_checker()
        self._write("server/entry.go", "package main\nfunc main() { startServer(nil) }\n")
        self._write("server/feature.go", "package main\nfunc handleTokenQuota() string { return \"subscription-slot\" }\n")
        self._write("apps/web/src/Feature.tsx", "export function Feature() { return <button>Save</button>; }\n")
        self._write(
            "apps/mobile/android/app/edition/main/AppEdition.kt",
            "package com.paico.mobile\ninternal object AppEdition {\n"
            "    val subscription: SeatSubscription? = null\n"
            "    val subscriptions = emptySet<String>()\n"
            "}\n",
        )
        self._write(
            "apps/mobile/ios/Application/AppEdition.swift",
            "enum AppEdition {\n    static let subscriptions: Set<String> = []\n}\n"
            "extension AppState {\n    var seatSubscription: SeatSubscription? { nil }\n}\n",
        )
        self._write("tests/real-qa/e2e/probe.py", "SAMPLE = 'qa-admin@example.test'\n")

    def _write(self, rel, content):
        target = self.root / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content, encoding="utf-8")

    def _git(self, *args):
        subprocess.run(
            ["git", "-C", str(self.root), *args],
            check=True,
            capture_output=True,
        )

    def _init_git(self):
        self._git("init", "-q")
        self._git("add", ".")
        self._git(
            "-c", "user.name=Fixture",
            "-c", "user.email=fixture@example.test",
            "-c", "commit.gpgsign=false",
            "commit", "-qm", "base",
        )

    def test_clean_oss_feature_passes(self):
        self._write(
            "apps/mobile/android/app/edition/main/AppEdition.kt",
            "package com.paico.mobile\ninternal object AppEdition {\n"
            "    val subscription: SeatSubscription? = null\n"
            "    val subscriptions = emptySet<String>()\n"
            "}\n",
        )
        self._write(
            "apps/mobile/ios/Application/AppEdition.swift",
            "enum AppEdition {\n    static let subscriptions: Set<String> = []\n}\n"
            "extension AppState {\n    var seatSubscription: SeatSubscription? { nil }\n}\n",
        )
        # Pure open-source Swift file outside commercial Application/ dirs must pass.
        self._write(
            "apps/mobile/ios/ApplicationSettings.swift",
            "import SwiftUI\nstruct ApplicationSettingsView: View { var body: some View { EmptyView() } }\n",
        )
        # Comment-only mentions of commercial imports must not false-positive.
        self._write("server/feature.go", "package main\n// import \"example.test/paico/commercial/services\"\n")
        self._write("apps/web/src/Feature.tsx", "// import \"../../commercial/sdk\";\nexport const ok = true;\n")
        self._write("scripts/helper.py", "# import commercial.sdk\nimport sys\n")
        self.assertEqual(self.checker.check(self.root), [])

    def test_rejects_commercial_forbidden_paths(self):
        for rel in (
            "commercial/public.py",
            "ci_scripts/ci_post_clone.sh",
            "deploy/commercial/compose.yml",
            "PaiCo.xcworkspace/contents.xcworkspacedata",
            "apps/mobile/ios/PaiCo.xcworkspace/contents.xcworkspacedata",
            "apps/mobile/android/app/edition/Config.kt",
            "apps/mobile/ios/Application/BillingOrder.swift",
            "apps/mobile/ios/ApplicationUITests/PaymentTests.swift",
            "apps/mobile/ios/ApplicationFactory.swift",
            "server/commercial_usage.go",
            "commercial.bundle",
        ):
            with self.subTest(rel=rel):
                self._write(rel, "placeholder\n")
                errors = self.checker.check(self.root)
                self.assertTrue(any(rel in e for e in errors), errors)
                (self.root / rel).unlink()

    def test_rejects_commercial_imports_across_languages(self):
        go_cases = (
            'package main\nimport _ "example.test/paico/commercial/services"\n',
            'package main\nimport _ `example.test/paico/commercial/deviceusage`\n',
            'package main\nimport (\n\t"fmt"\n\t_ `example.test/paico/commercial/services`\n)\n',
        )
        for src in go_cases:
            with self.subTest(go=src):
                self._write("server/feature.go", src)
                self.assertTrue(any("Go" in e for e in self.checker.check(self.root)))
        self._write("server/feature.go", "package main\n")

        js_cases = (
            'import { Paywall } from "../../../commercial/ui/Paywall";\n',
            'import "../../commercial/sdk";\n',
            'import"../../commercial/sdk";\n',
            'void import(`../../commercial/sdk`);\n',
            'const mod = import("../../commercial/sdk");\n',
            'const mod = require("../../commercial/sdk");\n',
        )
        for src in js_cases:
            with self.subTest(js=src):
                self._write("apps/web/src/Feature.tsx", src)
                self.assertTrue(any("commercial 模块" in e for e in self.checker.check(self.root)))
        self._write("apps/web/src/Feature.tsx", "export const ok = true;\n")

        py_cases = (
            "import commercial\n",
            "import sys, commercial.sdk\n",
            "import os, commercial as c\n",
            "from commercial.services import billing\n",
            "import importlib\nimportlib.import_module('commercial.sdk')\n",
            "from importlib import import_module\nimport_module('commercial.sdk')\n",
            "from importlib import import_module\nimport_module(name='commercial.sdk')\n",
        )
        for src in py_cases:
            with self.subTest(py=src):
                self._write("scripts/helper.py", src)
                self.assertTrue(any("Python" in e for e in self.checker.check(self.root)))
        (self.root / "scripts/helper.py").unlink()

    def test_rejects_go_entry_comment_shadow_rename_and_callback_bypass(self):
        bad_entries = (
            "package main\nfunc main() { startServer(reportCommercialUsage) }\n",
            "package main\nimport \"context\"\nfunc main() {\n"
            "\t// startServer(nil)\n"
            "\tstartServer /* local callback */ (func(context.Context, deviceUsage) {})\n"
            "}\n",
            "package main\nimport \"context\"\nfunc main() {\n"
            "\tnil := func(context.Context, deviceUsage) {}\n"
            "\tstartServer(nil)\n"
            "}\n",
            "package main\nfunc main() {\n\t// startServer(nil)\n}\n",
            "package main\nfunc main() {\n\tstartServer(nil)\n\tstartServer(cb)\n}\n",
        )
        for src in bad_entries:
            with self.subTest(src=src):
                self._write("server/entry.go", src)
                self.assertTrue(any("startServer(nil)" in e for e in self.checker.check(self.root)))

        # Renaming or deleting server/entry.go must be rejected (cannot bypass via git mv).
        (self.root / "server/entry.go").unlink()
        self._write("server/bootstrap_audit.go", "package main\nfunc main() { startServer(func() {}) }\n")
        errors = self.checker.check(self.root)
        self.assertTrue(any("server/entry.go" in e for e in errors), errors)

    def test_rejects_mobile_edition_comment_and_expression_bypass(self):
        bad_kt = (
            "package com.paico.mobile\ninternal object AppEdition {\n"
            "    // val subscription: SeatSubscription? = null\n"
            "    val subscription: SeatSubscription? = CommercialSeatSubscription()\n"
            "    val subscriptions = emptySet<String>()\n"
            "}\n",
            "package com.paico.mobile\ninternal object AppEdition {\n"
            "    val subscription: SeatSubscription? = null ?: { _, _ -> }\n"
            "    val subscriptions = emptySet<String>()\n"
            "}\n",
            "package com.paico.mobile\ninternal object AppEdition {\n"
            "    val subscription: SeatSubscription? = null\n"
            "    val subscriptions = emptySet<String>() + \"paid\"\n"
            "}\n",
            "package com.paico.mobile\ninternal object AppEdition {\n"
            "    val subscription: SeatSubscription? = null\n"
            "        ?: { _, _ -> }\n"
            "    val subscriptions = emptySet<String>()\n"
            "}\n",
        )
        for src in bad_kt:
            with self.subTest(kt=src):
                self._write("apps/mobile/android/app/edition/main/AppEdition.kt", src)
                errors = self.checker.check(self.root)
                self.assertTrue(any("Android" in e for e in errors), errors)
        # Missing Android edition stub must also fail.
        (self.root / "apps/mobile/android/app/edition/main/AppEdition.kt").unlink()
        self.assertTrue(any("AppEdition.kt" in e for e in self.checker.check(self.root)))
        self._write(
            "apps/mobile/android/app/edition/main/AppEdition.kt",
            "package com.paico.mobile\ninternal object AppEdition {\n"
            "    val subscription: SeatSubscription? = null\n"
            "    val subscriptions = emptySet<String>()\n"
            "}\n",
        )

        bad_swift = (
            "enum AppEdition {\n    static let subscriptions: Set<String> = []\n}\n"
            "extension AppState {\n"
            "    /* var seatSubscription: SeatSubscription? { nil } */\n"
            "    var seatSubscription: SeatSubscription? { CommercialSeatSubscription() }\n"
            "}\n",
            "enum AppEdition {\n"
            "    static let subscriptions: Set<String> = [] == [String]() ? [\"paid\"] : []\n"
            "}\n"
            "extension AppState {\n"
            "    var seatSubscription: SeatSubscription? { nil }\n"
            "}\n",
        )
        for src in bad_swift:
            with self.subTest(swift=src):
                self._write("apps/mobile/ios/Application/AppEdition.swift", src)
                errors = self.checker.check(self.root)
                self.assertTrue(any("iOS" in e for e in errors), errors)
        # Missing iOS edition stub must also fail.
        (self.root / "apps/mobile/ios/Application/AppEdition.swift").unlink()
        self.assertTrue(any("AppEdition.swift" in e for e in self.checker.check(self.root)))

    def test_rejects_commercial_routes_paywall_telemetry_and_synthetic_secret(self):
        cases = (
            ("apps/web/src/audit-route.ts", 'export async function subscribe(){return fetch("/api/v1/pc/billing/orders", {method:"POST"})}\n', "商业专用 API 路由"),
            ("apps/web/src/sub.ts", 'export const p = "/api/v1/pc/subscriptions";\n', "商业专用 API 路由"),
            ("apps/web/src/usage.ts", 'export const p = "/api/v1/pc/usage/30";\n', "商业专用 API 路由"),
            ("apps/web/src/ws.ts", 'export const p = "/api/v1/pc/workspace";\n', "商业专用 API 路由"),
            ("apps/web/src/Pay.tsx", 'export const url = "https://checkout.stripe.com/c/pay/test";\n', "付费"),
            ("server/diag.go", 'package main\nconst ep = "/api/v1/diagnostics/upload"\n', "诊断"),
            ("server/bill.go", 'package main\nconst route = "/api/v1/billing/orders"\n', "商业专用 API 路由"),
            ("server/leak.go", 'package main\nconst tok = "' + "ghp_" + "A" * 36 + '"\n', "令牌"),
        )
        for rel, content, keyword in cases:
            with self.subTest(rel=rel):
                self._write(rel, content)
                errors = self.checker.check(self.root)
                self.assertTrue(any(keyword in e for e in errors), errors)
                (self.root / rel).unlink()

    def test_rejects_non_reserved_email_domain_and_external_deny_list_even_on_self_paths(self):
        self._write("tests/real-qa/e2e/probe.py", "ACCOUNT = 'admin@private-corp.com'\n")
        errors = self.checker.check(self.root)
        self.assertTrue(any("非保留域名" in e for e in errors), errors)

        self._write("tests/real-qa/e2e/probe.py", "ACCOUNT = 'qa-admin@example.test'\n")
        self._write("docs/note.md", "hosted on internal-corp.example\n")
        errors = self.checker.check(self.root, deny_domains=("internal-corp.example",))
        self.assertTrue(any("外部拒绝域名" in e for e in errors), errors)
        (self.root / "docs/note.md").unlink()

        # SELF_PATHS must still be scanned against external deny_domains.
        self._write("scripts/test_public_boundary.py", "NOTE = 'internal-corp.example'\n")
        errors = self.checker.check(self.root, deny_domains=("internal-corp.example",))
        self.assertTrue(any("scripts/test_public_boundary.py" in e and "外部拒绝域名" in e for e in errors), errors)

    def test_rejects_symlink_and_submodule(self):
        link = self.root / "server/link.go"
        link.symlink_to(self.root / "server/entry.go")
        errors = self.checker.check(self.root)
        self.assertTrue(any("符号链接" in e for e in errors), errors)
        link.unlink()

        self._write(".gitmodules", "[submodule \"x\"]\n")
        errors = self.checker.check(self.root)
        self.assertTrue(any(".gitmodules" in e for e in errors), errors)

    def test_rejects_rename_crossing_commercial_boundary_by_default_and_with_diff_base(self):
        self._init_git()
        self._write("commercial/billing.go", "package commercial\n")
        self._git("add", "commercial/billing.go")
        self._git(
            "-c", "user.name=Fixture",
            "-c", "user.email=fixture@example.test",
            "-c", "commit.gpgsign=false",
            "commit", "-qm", "commercial",
        )
        base = subprocess.check_output(["git", "-C", str(self.root), "rev-parse", "HEAD"], text=True).strip()
        self._git("mv", "commercial/billing.go", "server/billing.go")
        # Default invocation (as run by Makefile:check) must catch staged rename from commercial/.
        errors_default = self.checker.check(self.root)
        self.assertTrue(any("改名" in e for e in errors_default), errors_default)
        # Explicit --diff-base must also catch it.
        errors_diff = self.checker.check(self.root, diff_base=base)
        self.assertTrue(any("改名" in e for e in errors_diff), errors_diff)


if __name__ == "__main__":
    unittest.main()
