"""Checks for security-sensitive operations in the Core-generated gateway contract."""
from urllib.parse import urlparse


def verify_reset_credits_contract(contract):
    expected = {
        ("GET", "/api/v1/nodes/{nodeId}/agents/{agentId}/reset-credits", "readCodexResetCredits"),
        ("POST", "/api/v1/nodes/{nodeId}/agents/{agentId}/reset-credits/consume", "consumeCodexResetCredit"),
    }
    security = {"alternatives": [{"requirements": [
        {"scheme": "oauth2", "type": "oauth2", "scopes": ["skiff.access"]}
    ]}]}
    actual = {
        (op["method"], op["path_template"], op["operation_id"])
        for route in contract["business_routes"]
        if route["path_prefix"] == "/api" and route["upstreams"] == ["http://skiff-server:8080"]
        for op in route["operations"] if op["security"] == security
    }
    if not expected <= actual:
        raise SystemExit("Codex reset card operations must require skiff.access in the Core runtime contract")


def verify_connector_contract(contract):
    root = "/api/v1/bots/{id}/connectors"
    item = root + "/{connectorId}"
    secured = {
        ("GET", root), ("POST", root), ("PATCH", item), ("DELETE", item),
        ("GET", item + "/status"), ("POST", item + "/test"),
        ("POST", item + "/rotate-secret"), ("POST", "/api/v1/sessions/{id}/close"),
        ("POST", "/api/v1/notifications/visibility"),
    }
    oauth = {"alternatives": [{"requirements": [
        {"scheme": "oauth2", "type": "oauth2", "scopes": ["skiff.access"]}
    ]}]}
    operations = {(op["method"], op["path_template"]): op["security"]
                  for route in contract["business_routes"] if route["upstreams"] == ["http://skiff-server:8080"]
                  for op in route["operations"]}
    if any(operations.get(key) != oauth for key in secured):
        raise SystemExit("Member connectors, session close and visibility must require skiff.access")
    if operations.get(("POST", "/api/v1/webhooks/inbound/{publicId}")) != {"alternatives": [{"requirements": []}]}:
        raise SystemExit("Inbound Webhooks require public access with application signature verification")
    if any(path.endswith("/wechat/callback") or path.startswith(("/api/v1/connectors", "/api/v1/bots/{id}/webhooks"))
           for _, path in operations):
        raise SystemExit("Legacy connector route still registered")


def _verify_skiff_operations(contract, expected, error):
    oauth = {"alternatives": [{"requirements": [
        {"scheme": "oauth2", "type": "oauth2", "scopes": ["skiff.access"]}
    ]}]}
    actual = {
        (op["method"], op["path_template"], op["operation_id"])
        for route in contract["business_routes"]
        if route["path_prefix"] == "/api" and route["upstreams"] == ["http://skiff-server:8080"]
        for op in route["operations"] if op["security"] == oauth
    }
    if not expected <= actual:
        raise SystemExit(error)


def verify_user_avatar_contract(contract):
    expected = {
        ("GET", "/api/v1/me/profile", "getUserProfile"),
        ("PATCH", "/api/v1/me/profile", "updateUserProfile"),
        ("PUT", "/api/v1/me/avatar", "putUserAvatar"),
        ("DELETE", "/api/v1/me/avatar", "deleteUserAvatar"),
        ("GET", "/api/v1/users/{userId}/avatar/{sha256}", "readUserAvatar"),
        ("HEAD", "/api/v1/users/{userId}/avatar/{sha256}", "headUserAvatar"),
    }
    ops = [op for route in contract["business_routes"] for op in route["operations"]
           if op["path_template"] in {path for _, path, _ in expected}
           or op["operation_id"] in {operation for _, _, operation in expected}]
    if len(ops) != len(expected):
        raise SystemExit("User avatar operations must be registered exactly once")
    _verify_skiff_operations(contract, expected, "Private user profile and avatar operations must require skiff.access")


def verify_user_avatar_identity(identity, origin):
    clients = {client["client_id"]: client for client in identity["clients"]}
    for name, workload, scope, audience, secret in (
        ("skiff-user-avatars", "wld_skiff_user_avatars", "file.seed", "/api/files", "FILE_SEED_CLIENT_SECRET"),
        ("skiff-user-avatar-directory", "wld_skiff_user_avatar_directory", "identity.directory.read", "/api/directory", "USER_AVATAR_DIRECTORY_CLIENT_SECRET"),
    ):
        client = clients.get(name, {})
        if (client.get("client_role") != "workload" or client.get("workload_id") != workload
                or client.get("allowed_scopes") != [scope] or client.get("allowed_resources") != [origin + audience]
                or client.get("client_secret_env") != secret
                or client.get("token_endpoint_auth_methods") != ["client_secret_basic"]
                or workload not in {w["id"] for w in identity["workloads"]}):
            raise SystemExit("Avatar workload must use only its dedicated audience and scope: " + name)



def verify_project_active_tasks_contract(contract):
    _verify_skiff_operations(contract, {
        ("GET", "/api/v1/projects/{id}/active-tasks", "listProjectActiveTasks"),
        ("GET", "/api/v1/tasks", "listTasks"),
        ("POST", "/api/v1/tasks", "createTask"),
        ("POST", "/api/v1/sessions/{id}/approvals/{approval}", "answerApproval"),
        ("POST", "/api/v1/tasks/{id}/start", "startTask"),
        ("PATCH", "/api/v1/tasks/{id}", "updateTask"),
        ("POST", "/api/v1/tasks/{id}/reopen", "reopenTask")
    }, "Project active tasks must require skiff.access in the Core runtime contract")


def verify_chat_queue_contract(contract):
    expected = {
        ("POST", "/api/v1/bots/{id}/chat", "plainChat"),
        ("POST", "/api/v1/sessions/{id}/stop", "stopChatSession"),
        ("DELETE", "/api/v1/sessions/{id}/queue/{messageId}", "cancelQueuedMessage"),
        ("POST", "/api/v1/sessions/{id}/queue/{messageId}/interrupt", "interruptWithQueuedMessage"),
    }
    _verify_skiff_operations(contract, expected, "Chat queue and interruption operations must require skiff.access in the Core runtime contract")


def verify_secrets_contract(contract):
    _verify_skiff_operations(contract, {
        ("GET", "/api/v1/secrets", "listSecrets"),
        ("POST", "/api/v1/secrets", "createSecret"),
        ("PATCH", "/api/v1/secrets/{id}", "updateSecret"),
        ("DELETE", "/api/v1/secrets/{id}", "deleteSecret"),
        ("POST", "/api/v1/secrets/{id}/reveal", "revealSecret"),
    }, "Secret management must require skiff.access in the Core runtime contract")


def verify_search_contract(contract):
    error = "Workspace search must require skiff.access in the Core runtime contract"
    matching = [op for route in contract["business_routes"] for op in route["operations"]
                if op["path_template"] == "/api/v1/search" or op["operation_id"] == "searchWorkspace"]
    if len(matching) != 1:
        raise SystemExit(error)
    _verify_skiff_operations(contract, {
        ("GET", "/api/v1/search", "searchWorkspace")
    }, error)


def verify_session_engine_switch_contract(contract):
    _verify_skiff_operations(contract, {
        ("GET", "/api/v1/chat-resources", "listChatResources"),
        ("PATCH", "/api/v1/bots/{id}", "update_bots"),
        ("PATCH", "/api/v1/sessions/{id}/state", "updateChatSession"),
        ("GET", "/api/v1/mcp-servers", "listMCPServers"),
        ("POST", "/api/v1/mcp-servers", "createMCPServer"),
        ("PATCH", "/api/v1/mcp-servers/{id}", "updateMCPServer"),
        ("POST", "/api/v1/mcp-servers/{id}/refresh", "refreshMCPServer"),
        ("DELETE", "/api/v1/mcp-servers/{id}", "deleteMCPServer"),
        ("GET", "/api/v1/cloud/agents", "listUserCloudAgents"),
        ("POST", "/api/v1/cloud/agents", "createCloudAccount"),
        ("POST", "/api/v1/cloud/agents/discover", "discoverCloudModels"),
        ("PATCH", "/api/v1/cloud/agents/{engine}", "updateCloudAccount"),
        ("DELETE", "/api/v1/cloud/agents/{engine}", "deleteUserCloudAgent"),
        ("POST", "/api/v1/cloud/agents/{engine}/test", "testCloudAccount"),
        ("POST", "/api/v1/cloud/agents/{engine}/login/start", "startCloudLogin"),
        ("GET", "/api/v1/cloud/agents/login/{session_id}", "getCloudLogin"),
        ("POST", "/api/v1/cloud/agents/login/{session_id}/callback", "submitCloudLogin"),
        ("POST", "/api/v1/cloud/agents/login/{session_id}/cancel", "cancelCloudLogin"),
        ("PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences")
    }, "Chat resources and preference changes must require skiff.access in the Core runtime contract")


def verify_memory_upkeep_contract(contract):
    _verify_skiff_operations(contract, {
        ("GET", "/api/v1/me/memory-upkeep", "getMemoryUpkeep"),
        ("PATCH", "/api/v1/me/memory-upkeep", "updateMemoryUpkeep"),
    }, "Personal memory upkeep settings must require skiff.access")

def verify_workspace_control_contract(contract):
    _verify_skiff_operations(contract, {
        ("GET", "/api/v1/projects/{id}/nodes", "listProjectNodes"),
        ("PATCH", "/api/v1/projects/{id}/nodes/{nodeId}", "updateProjectNodeRelation"),
        ("POST", "/api/v1/sessions/{id}/workspace-action", "answerWorkspaceAction"),
        ("POST", "/api/v1/sessions/{id}/worker-decision", "answerWorkerDecision"),
    }, "Workbench configuration relations and confirmations must require skiff.access")



def verify_cloud_chat_admin_gateway(gateway):
    path = "/api/v1/admin/cloud-chat-defaults"
    routes = [r for r in gateway["system_routes"] if path.startswith(r["path_prefix"])]
    route = max(routes, key=lambda r: len(r["path_prefix"]), default={})
    if (route.get("path_prefix") != "/api/v1/admin"
            or route.get("upstreams") != ["http://skiff-server:8080"]
            or route.get("auth_mode") != "disabled"
            or route.get("forward_access_key") is not True
            or route.get("strip_prefix", False)):
        raise SystemExit("Platform chat defaults must reach Core with the administrator Bearer credential")


def verify_browser_session_gateway(gateway, host):
    """Identity owns cookie-session renewal; don't route to Core or strip /oauth2."""
    path = "/oauth2/browser-session"
    routes = [r for r in gateway["system_routes"]
              if host in r["hosts"] and path.startswith(r["path_prefix"])]
    route = max(routes, key=lambda r: len(r["path_prefix"]), default={})
    if (route.get("path_prefix") != "/oauth2"
            or route.get("service") != "identity"
            or route.get("upstreams") != ["http://identity-provider:18081"]
            or route.get("auth_mode") != "disabled"
            or route.get("strip_prefix", False)):
        raise SystemExit("Browser session renewal must reach Identity unchanged for cookie authentication")


def push_admin_route(host):
    return {"service":"skiff-push-admin","hosts":[host],"path_prefix":"/push/v1/admin",
            "upstreams":["http://skiff-server:8080"], "auth_mode":"required",
            "forward_access_key":True}


def verify_push_gateway(gateway, host):
    routes = [r for r in gateway["system_routes"] if r["path_prefix"].startswith("/push")]
    if routes != [push_admin_route(host)]:
        raise SystemExit("Push admin must use the authenticated Core admin proxy; no public message or service routes")
    if "push-service" not in gateway["security"]["allowed_upstream_dns_suffixes"]:
        raise SystemExit("Push service must be explicitly allowed by gateway")


def verify_push_contract(contract, origin):
    routes = [r for r in contract["business_routes"] if r["path_prefix"].startswith("/push")]
    expected = {("POST","/push/v1/devices/register","registerPushDevice"),
                ("POST","/push/v1/devices/{deviceId}/heartbeat","heartbeatPushDevice"),
                ("DELETE","/push/v1/devices/{deviceId}","unregisterPushDevice")}
    if len(routes) != 1:
        raise SystemExit("Expected exactly one Push device business route")
    route = routes[0]
    actual = {(op["method"],op["path_template"],op["operation_id"]) for op in route["operations"]}
    if (route["path_prefix"] != "/push" or route.get("strip_prefix") is not True
            or route["hosts"] != [urlparse(origin).hostname] or route["service"] != "skiff-push-devices"
            or route["upstreams"] != ["http://push-service:18311"]
            or route["allowed_upstream_dns_suffixes"] != ["push-service"]
            or route["resource_uri"] != origin + "/api/skiff"
            or actual != expected or len(route["operations"]) != len(expected)
            or any(op["security"] != {"alternatives":[{"requirements":[{"scheme":"oauth2",
                "type":"oauth2","scopes":["skiff.access"]}]}]} for op in route["operations"])):
        raise SystemExit("Push device route must strip /push and enforce the existing Skiff audience and scope")
