import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from dev import public_config


class PublicConfigTest(unittest.TestCase):
    def test_origin_precedence_and_normalization(self):
        with tempfile.TemporaryDirectory() as tmp, patch.dict("os.environ", {"SKIFF_PUBLIC_ORIGIN": ""}):
            local = Path(tmp) / "skiff.local.json"
            with patch.object(public_config, "LOCAL", local):
                self.assertEqual(public_config.public_origin(), "https://paico.example.com")
                local.write_text('{"deploy_public_origin":"https://local.example.test:9443/"}')
                self.assertEqual(public_config.public_origin(), "https://local.example.test:9443")
                with patch.dict("os.environ", {"SKIFF_PUBLIC_ORIGIN": "https://env.example.test"}):
                    self.assertEqual(public_config.public_origin(), "https://env.example.test")
                    self.assertEqual(public_config.public_origin("https://cli.example.test:443"), "https://cli.example.test")

    def test_invalid_origin_cannot_be_interpolated_into_nginx(self):
        for origin in ("http://example.test", "https://example.test/path", "https://a@example.test",
                       "https://example.test:65536", "https://.example.test", "https://example.test; include bad"):
            with self.subTest(origin=origin), self.assertRaises(SystemExit):
                public_config.render_edge(origin)

    def test_edge_defaults_and_operator_extension(self):
        origin = "https://paico.example.com"
        default = public_config.render_edge(origin)
        self.assertIn("X-Forwarded-Port 443;", default)
        self.assertNotIn("@EXTRA_SERVER_BLOCKS@", default)
        extra = "server { listen 8443; server_name extra.example.test; }"
        custom = public_config.render_edge(origin + ":9443", extra)
        self.assertIn("X-Forwarded-Port 9443;", custom)
        self.assertIn("https://paico.example.com:9443$request_uri", custom)
        self.assertIn(extra, custom)
        self.assertNotIn(extra, default)
