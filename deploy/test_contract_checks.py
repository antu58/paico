import json
import unittest
from copy import deepcopy
from unittest.mock import patch

from verify_gateway_contract import running, verify

from contract_checks import verify_chat_queue_contract, verify_host_contract


class GatewayContractTest(unittest.TestCase):
    def setUp(self):
        core = {"business_routes": [{"service": "skiff", "path_prefix": "/api", "upstreams": ["http://skiff-server:8080"],
                 "operations": [
                     dict(method="POST", path_template="/api/v1/nodes/{nodeId}/tools/{tool}/{operation}",
                          operation_id="manageDeviceTool", security={"oauth": True}),
                     dict(method="GET", path_template="/api/v1/next", operation_id="futureOp", security={}),
                 ]}]}
        self.core = core

    @patch("verify_gateway_contract.subprocess.check_output")
    def test_uses_gateway_mount_not_generated_source(self, read):
        config = {"runtime_contract": {"file": "/etc/skiff/runtime-contract.json", "gateway_group": "fixture"}}
        mounted = deepcopy(self.core)
        mounted["gateway_group"] = "fixture"
        del mounted["business_routes"][0]["operations"][0]
        read.side_effect = map(json.dumps, (self.core, config, mounted))
        with self.assertRaisesRegex(SystemExit, "manageDeviceTool"):
            running("core", "gateway")
        self.assertEqual(read.call_args.args[0], ["docker", "exec", "gateway", "cat", "/etc/skiff/runtime-contract.json"])

    def test_missing_or_changed_operation_blocks_release(self):
        core = self.core
        verify(core, deepcopy(core))
        for index, change in [(0, None), (1, None), (0, {"security": {}}), (1, {"method": "POST"})]:
            mounted = deepcopy(core)
            ops = mounted["business_routes"][0]["operations"]
            if change is None:
                del ops[index]
            else:
                ops[index].update(change)
            with self.subTest(index=index, change=change), self.assertRaisesRegex(SystemExit, "futureOp" if index else "manageDeviceTool"):
                verify(core, mounted)


class HostContractTest(unittest.TestCase):
    def test_topics_and_file_previews_require_owner_scope(self):
        with patch("contract_checks._verify_skiff_operations") as check:
            verify_host_contract({"business_routes": []})
        self.assertTrue({
            ("GET", "/api/v1/bots/{id}/topics", "listTopics"),
            ("POST", "/api/v1/bots/{id}/topics", "createTopic"),
            ("PATCH", "/api/v1/sessions/{id}/topic", "updateTopic"),
            ("POST", "/api/v1/sessions/{id}/topic-split", "decideTopicSplit"),
            ("GET", "/api/v1/message-resources/{id}", "getMessageResource"),
            ("GET", "/api/v1/message-resources/{id}/files/{file}", "readMessageFile"),
        } <= check.call_args.args[1])

    def test_title_generation_requires_owner_scope(self):
        with patch("contract_checks._verify_skiff_operations") as check:
            verify_host_contract({"business_routes": []})
        self.assertIn(("POST", "/api/v1/sessions/{id}/title/generate", "generateChatSessionTitle"),
                      check.call_args.args[1])

    def test_no_legacy_routes_or_standalone_memory_access(self):
        for method, path in (
            ("POST", "/internal/tools/dispatch_worker"),
            ("GET", "/api/v1/projects/{id}/active-tasks"),
            ("PATCH", "/api/v1/project-groups/{id}"),
            ("GET", "/api/v1/cloud/agents"),
            ("GET", "/api/v1/admin/cloud-providers"),
            ("GET", "/api/v1/me/token-usage"),
            ("GET", "/api/v1/chat-resources"),
            ("GET", "/api/v1/bots/{id}/memory"),
            ("PUT", "/api/v1/bots/{id}/memory"),
            ("POST", "/api/v1/bots/{id}/memory/entries"),
        ):
            with self.subTest(path=path), self.assertRaisesRegex(SystemExit, "legacy operation"):
                verify_host_contract({"business_routes": [{"operations": [
                    {"method": method, "path_template": path}
                ]}]})


class ChatQueueContractTest(unittest.TestCase):
    def setUp(self):
        oauth = {"alternatives": [{"requirements": [
            {"scheme": "oauth2", "type": "oauth2", "scopes": ["skiff.access"]}
        ]}]}
        operations = [
            ("POST", "/api/v1/bots/{id}/chat", "plainChat"),
            ("POST", "/api/v1/sessions/{id}/stop", "stopChatSession"),
            ("DELETE", "/api/v1/sessions/{id}/queue/{messageId}", "cancelQueuedMessage"),
            ("POST", "/api/v1/sessions/{id}/queue/{messageId}/interrupt", "interruptWithQueuedMessage"),
        ]
        self.route = {
            "path_prefix": "/api",
            "upstreams": ["http://skiff-server:8080"],
            "operations": [dict(method=method, path_template=path, operation_id=op, security=oauth)
                           for method, path, op in operations],
        }
        self.contract = {"business_routes": [self.route]}

    def test_accepts_authenticated_core_operations(self):
        verify_chat_queue_contract(self.contract)

    def test_rejects_missing_operation(self):
        self.route["operations"].pop()
        with self.assertRaises(SystemExit):
            verify_chat_queue_contract(self.contract)

    def test_rejects_public_operation(self):
        self.route["operations"][1]["security"] = {"alternatives": [{"requirements": []}]}
        with self.assertRaises(SystemExit):
            verify_chat_queue_contract(self.contract)

    def test_rejects_wrong_upstream(self):
        self.route["upstreams"] = ["http://skiff-bot-runtime:8090"]
        with self.assertRaises(SystemExit):
            verify_chat_queue_contract(self.contract)


class VisibilityContractTest(unittest.TestCase):
    def test_visibility_is_an_authenticated_core_write(self):
        from contract_checks import verify_connector_contract
        oauth = {"alternatives": [{"requirements": [
            {"scheme": "oauth2", "type": "oauth2", "scopes": ["skiff.access"]}
        ]}]}
        public = {"alternatives": [{"requirements": []}]}
        root = "/api/v1/bots/{id}/connectors"
        item = root + "/{connectorId}"
        operations = [dict(method=m, path_template=p, security=oauth) for m, p in [
            ("GET", root), ("POST", root), ("PATCH", item), ("DELETE", item),
            ("GET", item + "/status"), ("POST", item + "/test"),
            ("POST", item + "/rotate-secret"), ("POST", "/api/v1/sessions/{id}/close"),
        ]]
        operations.append(dict(method="POST", path_template="/api/v1/webhooks/inbound/{publicId}", security=public))
        contract = {"business_routes": [{"upstreams": ["http://skiff-server:8080"], "operations": operations}]}
        with self.assertRaises(SystemExit):
            verify_connector_contract(contract)
        operations.append(dict(method="POST", path_template="/api/v1/notifications/visibility", security=public))
        with self.assertRaises(SystemExit):
            verify_connector_contract(contract)
        operations[-1]["security"] = oauth
        verify_connector_contract(contract)
        for path in ("/api/v1/connectors", "/api/v1/bots/{id}/webhooks/{webhookId}/test"):
            operations.append(dict(method="POST", path_template=path, security=oauth))
            with self.assertRaises(SystemExit):
                verify_connector_contract(contract)
            operations.pop()


class SecretsContractTest(unittest.TestCase):
    def test_secret_routes_require_oauth(self):
        from contract_checks import verify_secrets_contract
        oauth = {"alternatives": [{"requirements": [
            {"scheme": "oauth2", "type": "oauth2", "scopes": ["skiff.access"]}
        ]}]}
        ops = [dict(method=method, path_template="/api/v1/nodes/{nodeId}/secrets" + suffix, operation_id=name, security=oauth)
               for method, suffix, name in [("GET", "", "listNodeSecrets"), ("PUT", "/{name}", "putNodeSecret"),
                                            ("DELETE", "/{name}", "deleteNodeSecret")]]
        contract = {"business_routes": [{"path_prefix": "/api", "upstreams": ["http://skiff-server:8080"], "operations": ops}]}
        verify_secrets_contract(contract)
        for op in ops:
            op["security"] = {"alternatives": [{"requirements": []}]}
            with self.assertRaises(SystemExit):
                verify_secrets_contract(contract)
            op["security"] = oauth


class SearchContractTest(unittest.TestCase):
    def test_search_requires_exact_oauth_operation(self):
        from contract_checks import verify_search_contract
        oauth = {"alternatives": [{"requirements": [
            {"scheme": "oauth2", "type": "oauth2", "scopes": ["skiff.access"]}
        ]}]}
        operation = dict(method="GET", path_template="/api/v1/search",
                         operation_id="searchWorkspace", security=oauth)
        route = dict(path_prefix="/api", upstreams=["http://skiff-server:8080"],
                     operations=[operation])
        contract = dict(business_routes=[route])
        verify_search_contract(contract)
        for key, wrong in [("method", "POST"), ("path_template", "/api/search"),
                           ("operation_id", "search"), ("security", {"alternatives": [{"requirements": []}]})]:
            original = operation[key]
            operation[key] = wrong
            with self.assertRaises(SystemExit):
                verify_search_contract(contract)
            operation[key] = original
        route["operations"].append(dict(operation, security={"alternatives": [{"requirements": []}]}))
        with self.assertRaises(SystemExit):
            verify_search_contract(contract)
        route["operations"].pop()
        route["upstreams"] = ["http://skiff-bot-runtime:8090"]
        with self.assertRaises(SystemExit):
            verify_search_contract(contract)


class BrowserSessionGatewayTest(unittest.TestCase):
    def test_browser_session_uses_identity_cookie_auth(self):
        from contract_checks import verify_browser_session_gateway
        host = "skiff.example.test"
        route = {"service": "identity", "hosts": [host], "path_prefix": "/oauth2",
                 "upstreams": ["http://identity-provider:18081"], "auth_mode": "disabled"}
        gateway = {"system_routes": [dict(route, path_prefix="/"), route]}
        verify_browser_session_gateway(gateway, host)
        for key, wrong in [("upstreams", ["http://skiff-server:8080"]),
                           ("auth_mode", "required"), ("strip_prefix", True),
                           ("hosts", ["other.example.test"])]:
            original = route.copy()
            route[key] = wrong
            with self.assertRaises(SystemExit):
                verify_browser_session_gateway(gateway, host)
            route.clear()
            route.update(original)
        gateway["system_routes"].append(dict(route, path_prefix="/oauth2/browser-session", service="skiff"))
        with self.assertRaises(SystemExit):
            verify_browser_session_gateway(gateway, host)
