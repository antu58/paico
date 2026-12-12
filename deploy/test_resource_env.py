import tempfile
import unittest
from pathlib import Path

from resource_env import prepare_resource_env


class ResourceEnvTest(unittest.TestCase):
    def test_migrate_runtime_secret_without_rotation(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            envfile = directory / ".env"
            legacy = "'" + "a" * 64 + "'"
            original = "# private configuration\nPI_RUNTIME_SECRET=" + legacy
            envfile.write_text(original)
            envfile.chmod(0o600)
            prepare_resource_env(directory, envfile)
            migrated = envfile.read_text()
            self.assertTrue(migrated.startswith(original + "\n"))
            self.assertIn("BOT_RUNTIME_SECRET=" + legacy + "\n", migrated)
            prepare_resource_env(directory, envfile)
            self.assertEqual(envfile.read_text(), migrated)
            self.assertEqual(envfile.stat().st_mode & 0o777, 0o600)

    def test_new_secret_wins_and_proxy_only_env_preserves_bypass_hosts(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            envfile = directory / ".env"
            envfile.write_text("BOT_RUNTIME_SECRET=" + "b" * 64 + "\nPI_RUNTIME_SECRET=" + "a" * 64 + "\n")
            source = directory / "pi-llm.env"
            source.write_text("HTTPS_PROXY='http://proxy.test:7890'\nhttp_proxy=http://proxy.test:7890\n"
                              "NO_PROXY='operator.internal,localhost' # private bypass\nno_proxy=other.internal\n"
                              "SOME_MODEL_KEY=not-for-runtime\n")
            prepare_resource_env(directory, envfile)
            self.assertEqual(envfile.read_text().count("BOT_RUNTIME_SECRET="), 1)
            self.assertTrue(envfile.read_text().startswith("BOT_RUNTIME_SECRET=" + "b" * 64 + "\n"))
            proxy = directory / "pi-proxy.env"
            values = dict(line.split("=", 1) for line in proxy.read_text().splitlines())
            self.assertEqual(values["HTTPS_PROXY"], "'http://proxy.test:7890'")
            self.assertEqual(values["http_proxy"], "http://proxy.test:7890")
            self.assertEqual(values["NO_PROXY"], values["no_proxy"])
            self.assertTrue(set(values["NO_PROXY"].split(",")) >= {
                "skiff-server", "skiff-resource", "skiff-bot-runtime", "skiff-cloud-node",
                "127.0.0.1", "localhost", "::1", "operator.internal", "other.internal"})
            self.assertNotIn("SOME_MODEL_KEY", values)
            self.assertEqual(proxy.stat().st_mode & 0o777, 0o600)
