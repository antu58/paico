import unittest

from contract_checks import verify_chat_queue_contract, verify_host_contract


class HostContractTest(unittest.TestCase):
    def test_no_legacy_routes_or_memory_writer(self):
        for method, path in (
            ("POST", "/internal/tools/dispatch_worker"),
            ("GET", "/api/v1/projects/{id}/active-tasks"),
            ("PATCH", "/api/v1/project-groups/{id}"),
            ("GET", "/api/v1/cloud/agents"),
            ("GET", "/api/v1/admin/cloud-providers"),
            ("GET", "/api/v1/me/token-usage"),
            ("GET", "/api/v1/chat-resources"),
            ("PUT", "/api/v1/bots/{id}/memory"),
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
        ops = [dict(method=method, path_template="/api/v1/secrets" + suffix, operation_id=name, security=oauth)
               for method, suffix, name in [("GET", "", "listSecrets"), ("POST", "", "createSecret"),
                                            ("PATCH", "/{id}", "updateSecret"), ("DELETE", "/{id}", "deleteSecret"),
                                            ("POST", "/{id}/reveal", "revealSecret")]]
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
