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
    }
    oauth = {"alternatives": [{"requirements": [
        {"scheme": "oauth2", "type": "oauth2", "scopes": ["skiff.access"]}
    ]}]}
    operations = {(op["method"], op["path_template"]): op["security"]
                  for route in contract["business_routes"] if route["upstreams"] == ["http://skiff-server:8080"]
                  for op in route["operations"]}
    if any(operations.get(key) != oauth for key in secured):
        raise SystemExit("Member connectors and session close must require skiff.access")
    if operations.get(("POST", "/api/v1/webhooks/inbound/{publicId}")) != {"alternatives": [{"requirements": []}]}:
        raise SystemExit("Inbound Webhooks require public access with application signature verification")
    if any(path.endswith("/wechat/callback") for _, path in operations):
        raise SystemExit("Legacy WeCom callback still registered")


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
        ("GET", "/api/v1/projects/{id}/tasks", "listProjectTasks"),
        ("POST", "/api/v1/projects/{id}/tasks", "createProjectTask"),
        ("POST", "/api/v1/tasks/{id}/start", "startTask"),
        ("POST", "/api/v1/tasks/{id}/done", "doneTask"),
        ("PATCH", "/api/v1/tasks/{id}", "updateTask"),
        ("POST", "/api/v1/tasks/{id}/complete", "completeTask"),
        ("POST", "/api/v1/tasks/{id}/cancel", "cancelTask"),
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
        ("PATCH", "/api/v1/bots/{id}/chat-defaults", "updateBotChatDefaults"),
        ("GET", "/api/v1/chat-resources", "listChatResources"),
        ("GET", "/api/v1/chat/resources", "listChatResourcesAlias")
    }, "Chat resource reads and platform-managed preference rejection must require skiff.access in the Core runtime contract")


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


# Shared Gateway retains its existing 22 MiB limit. A dedicated listener only
# matches release routes, leaving ordinary business payload limits unchanged.
RELEASE_REQUEST_BYTES = (1 << 30) + (1 << 20)  # 1 GiB artifact + multipart envelope

def release_gateway_config(gateway, host, edge_ip, core_ip, release_ip):
    return {
        "environment": gateway["environment"],
        "server": {"http_addr": ":8080", "upstream_response_header_timeout": "30m",
                   "max_body_bytes": RELEASE_REQUEST_BYTES},
        "identity": gateway["identity"],
        "security": {
            "require_backend_tls": False,
            # Identity resolves dynamically inside the same private backend.
            # Route-level policies below still pin both data-plane peers.
            "allowed_upstream_cidrs": gateway["security"]["allowed_upstream_cidrs"],
            "allowed_upstream_dns_suffixes": ["identity-provider", "skiff-server", "release-service"],
            "trusted_proxy_cidrs": [edge_ip + "/32"],
            "rate_limit": gateway["security"]["rate_limit"],
            "duplicate_request": gateway["security"]["duplicate_request"],
        },
        "system_routes": [
            {"service": "skiff-release-admin", "hosts": [host], "path_prefix": "/release/v1/admin",
             "upstreams": ["http://skiff-server:8080"], "auth_mode": "required", "forward_access_key": True,
             "allowed_upstream_cidrs": [core_ip + "/32"], "allowed_upstream_dns_suffixes": ["skiff-server"]},
            {"service": "skiff-release-public", "hosts": [host], "path_prefix": "/release/v1/public",
             "upstreams": ["http://release-service:18321/v1/public"], "strip_prefix": True,
             "auth_mode": "disabled", "forward_access_key": False,
             "allowed_upstream_cidrs": [release_ip + "/32"], "allowed_upstream_dns_suffixes": ["release-service"]},
        ],
    }

def verify_release_gateway(gateway, release, host, edge_ip, core_ip, release_ip):
    if gateway["server"]["max_body_bytes"] != 22 * 1024 * 1024:
        raise SystemExit("Shared Gateway body size must remain 22 MiB")
    if any(route["path_prefix"].startswith("/release") for route in gateway["system_routes"]):
        raise SystemExit("Release routes belong only to the dedicated Gateway")
    if release != release_gateway_config(gateway, host, edge_ip, core_ip, release_ip):
        raise SystemExit("Release Gateway must route only public anonymous and Core-authenticated admin paths")
    if release["server"]["max_body_bytes"] < RELEASE_REQUEST_BYTES:
        raise SystemExit("Release Gateway must accept a 1 GiB artifact plus multipart overhead")

def verify_release_edge(nginx):
    for prefix, required in [
        ("/release/v1/admin/", ["proxy_pass http://release_gateway;", "client_max_body_size 1025m;",
                                "proxy_request_buffering off;", "proxy_buffering off;",
                                "proxy_send_timeout 3600s;", "proxy_read_timeout 3600s;"]),
        ("/release/v1/public/", ["proxy_pass http://release_gateway;", "proxy_buffering off;",
                                 "proxy_read_timeout 3600s;"]),
    ]:
        span = nginx.split("location " + prefix + " {", 1)
        if len(span) != 2 or any(value not in span[1].split("}", 1)[0] for value in required):
            raise SystemExit("Release edge must preserve streaming and generous upload/download limits: " + prefix)
    if "absolute_redirect off;" not in nginx or "port_in_redirect off;" not in nginx:
        raise SystemExit("Release edge must use relative redirects")


def verify_release_compose(compose, gateway, release, confidential, nginx):
    """Validate resolved Compose configuration (not raw interpolation text)."""
    import ipaddress

    services = compose["services"]
    def need(condition, message):
        if not condition:
            raise SystemExit(message)

    def env(name):
        return services[name]["environment"]

    def ip(name):
        return services[name]["networks"]["backend"]["ipv4_address"]

    def deps(name, **expected):
        actual = services[name].get("depends_on", {})
        for key, condition in expected.items():
            need(actual.get(key.replace("_", "-"), {}).get("condition") == condition,
                 name + ": missing dependency " + key)

    names = ["gateway", "edge-nginx", "skiff-server", "release-gateway", "release-service", "release-file-service"]
    fixed = [ipaddress.ip_address(ip(name)) for name in names]
    network = compose["networks"]["backend"]["ipam"]["config"][0]
    subnet, dynamic = ipaddress.ip_network(network["subnet"]), ipaddress.ip_network(network["ip_range"])
    need(len(set(fixed)) == len(fixed) and all(value in subnet and value not in dynamic for value in fixed),
         "Release addresses must be distinct, static backend IPs")
    host = urlparse(env("release-service")["RELEASE_PUBLIC_BASE_URL"]).hostname
    verify_release_gateway(gateway, release, host, ip("edge-nginx"), ip("skiff-server"), ip("release-service"))
    verify_release_edge(nginx)
    deps("edge-nginx", release_gateway="service_healthy", gateway="service_healthy")
    deps("release-gateway", skiff_server="service_healthy", identity_provider="service_healthy", redis="service_healthy")
    deps("release-db-init", postgres="service_healthy")
    deps("release-migrate", release_db_init="service_completed_successfully")
    deps("release-app-init", release_migrate="service_completed_successfully")
    deps("release-service", release_app_init="service_completed_successfully", release_file_service="service_healthy",
         identity_provider="service_healthy")
    deps("release-file-service", identity_provider="service_healthy", skiff_server="service_healthy")
    need("release-service" not in services["skiff-server"].get("depends_on", {}), "Core must boot independently")
    for name in ("release-gateway","release-service","release-file-service","release-db-init","release-migrate","release-app-init"):
        need(services[name].get("read_only") is True and not services[name].get("ports"), name + ": must be read-only and private")
    for name in ("release-gateway","release-service","release-file-service","skiff-server"):
        need({"release-gateway","release-service","release-file-service","identity-provider","skiff-server"}
             <= set(env(name)["NO_PROXY"].split(",")), name + ": internal release services missing from NO_PROXY")
    core, rel, rf, shared = (env(n) for n in ("skiff-server","release-service","release-file-service","file-service"))
    need(core["RELEASE_GATEWAY_IP"] == ip("release-gateway") and core["RELEASE_FILE_SERVICE_IP"] == ip("release-file-service")
         and set(rel["RELEASE_TRUSTED_GATEWAY_CIDRS"].split(",")) == {ip("release-gateway")+"/32",ip("skiff-server")+"/32"},
         "Core and Release must trust only the dedicated fixed peers")
    need(rel["RELEASE_FILE_CONTROL_URL"] == "http://release-file-service:18301" and
         rel["RELEASE_FILE_DATA_URL"] == "http://release-file-service:18302" and
         core["FILE_CONTROL_URL"] == "http://file-service:18301",
         "Release artifacts must not share private File Platform storage")
    need(rf["FILE_WORKLOAD_RESOURCE"] == rel["RELEASE_FILE_WORKLOAD_RESOURCE"] != shared["FILE_WORKLOAD_RESOURCE"]
         and rf["FILE_INTROSPECTION_CLIENT_ID"] != shared["FILE_INTROSPECTION_CLIENT_ID"]
         and rf["FILE_INTROSPECTION_CLIENT_SECRET"] != shared["FILE_INTROSPECTION_CLIENT_SECRET"]
         and rf["ORG_INTERNAL_TOKEN"] == core["RELEASE_FILE_AUTH_TOKEN"] != shared["ORG_INTERNAL_TOKEN"]
         and rf["FILE_INTERNAL_SERVICE_NAME"] == "release-file-service"
         and rf["ORGANIZATION_INTERNAL_URL"] == "http://skiff-server:8080/internal/release-file",
         "Release File Platform must have an isolated audience, introspection and callback")

    verify_user_avatar_identity(confidential, core["IDENTITY_ISSUER"])
    directory_secret = core.get("USER_AVATAR_DIRECTORY_CLIENT_SECRET")
    need(bool(directory_secret) and directory_secret != core["FILE_SEED_CLIENT_SECRET"]
         and directory_secret == env("identity-provider").get("USER_AVATAR_DIRECTORY_CLIENT_SECRET")
         and directory_secret == env("identity-bootstrap").get("USER_AVATAR_DIRECTORY_CLIENT_SECRET")
         and "USER_AVATAR_DIRECTORY_CLIENT_SECRET" not in rf
         and "USER_AVATAR_DIRECTORY_CLIENT_SECRET" not in shared,
         "Avatar directory-read credential must be separate and limited to Identity and Core")
    clients = {c["client_id"]:c for c in confidential["clients"]}
    workload = clients[rel["RELEASE_FILE_CLIENT_ID"]]
    resource_server = clients[rf["FILE_INTROSPECTION_CLIENT_ID"]]
    need(workload["client_role"] == "workload" and workload["workload_id"] == "wld_skiff_release_platform"
         and workload["allowed_resources"] == [rf["FILE_WORKLOAD_RESOURCE"]]
         and workload["allowed_scopes"] == [rel["RELEASE_FILE_WORKLOAD_SCOPE"]]
         and workload["client_secret_env"] == "RELEASE_FILE_CLIENT_SECRET"
         and resource_server["client_role"] == "resource_server"
         and resource_server["introspection_resources"] == [rf["FILE_WORKLOAD_RESOURCE"]]
         and resource_server["client_secret_env"] == "RELEASE_FILE_INTROSPECTION_SECRET", "Release OAuth contract mismatch")
    for name, vol, target in (("release-service","release-staging","/var/lib/release-platform"),
                               ("release-file-service","release-file-data","/var/lib/file-platform/files"),
                               ("file-service","file-data","/var/lib/file-platform/files")):
        need(any(v.get("type") == "volume" and v.get("source") == vol and v.get("target") == target
                 for v in services[name]["volumes"]), name + ": separate persistent storage required")
    need(int(rel["RELEASE_MAX_ARTIFACT_BYTES"]) == 1 << 30 and rel["RELEASE_AUTO_MIGRATE"] == "false"
         and urlparse(rel["RELEASE_DATABASE_URL"]).path == "/release"
         and rel["RELEASE_PUBLIC_BASE_URL"].endswith("/release"),
         "Release requires dedicated DB, explicit migration and 1 GiB artifact capacity")


if __name__ == "__main__":
    import argparse
    import json
    from pathlib import Path

    parser = argparse.ArgumentParser(description="Validate a rendered release deployment")
    for name in ("compose", "gateway", "release-gateway", "identity", "nginx"):
        parser.add_argument("--"+name, type=Path, required=True)
    options = parser.parse_args()
    verify_release_compose(*(json.loads(path.read_text()) for path in (
        options.compose, options.gateway, options.release_gateway, options.identity)), options.nginx.read_text())
    print("PASS: release gateway, file audience, private storage, static peers, dependencies, streaming and NO_PROXY")
