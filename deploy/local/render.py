#!/usr/bin/env python3
"""Generate local-only secret/config files; never print secrets."""
import argparse
import json
import ipaddress
import os
from pathlib import Path
import secrets
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from resource_env import prepare_resource_env
from user_avatar_env import prepare_user_avatar_env, user_avatar_identity
from contract_checks import verify_user_avatar_contract, verify_user_avatar_identity
from event_env import prepare_event_env
from push_env import prepare_push_env
from release_env import prepare_release_env, release_file_identity
from contract_checks import release_gateway_config, verify_release_gateway, verify_release_edge
from contract_checks import verify_reset_credits_contract, verify_connector_contract, verify_chat_queue_contract, verify_project_active_tasks_contract, verify_search_contract, verify_session_engine_switch_contract, verify_memory_upkeep_contract, verify_cloud_chat_admin_gateway, push_admin_route, verify_push_gateway, verify_push_contract
from contract_checks import verify_workspace_control_contract, verify_browser_session_gateway

here = Path(__file__).resolve().parent
local = here / ".local"
envfile = here / ".env"
parser = argparse.ArgumentParser()
mode = parser.add_mutually_exclusive_group()
mode.add_argument("--contract", action="store_true", help="regenerate the local gateway and runtime contracts")
mode.add_argument("--public-clients", action="store_true", help="print public client configuration without writing any files")
args = parser.parse_args()


# The Identity account frontend uses the /skiff/operations/ registration in
# Compose. The separate Skiff public client retains its own callback.
def public_clients(origin):
    return {"clients":[{
        "client_id":"skiff-local-cli", "name":"PaiCo Local CLI",
        "redirect_uris":[origin+"/skiff/callback"],
        "allow_account_center_self_service":True,
        "allowed_scopes":["openid","profile","skiff.access","account:read","account:write"],
        "allowed_resources":[origin+"/api/skiff"], "allowed_login_ways":["self"],
        "session_idle_timeout_seconds":2592000,
        "grant_types":["authorization_code","refresh_token","urn:identity:params:oauth:grant-type:personal_access_token"]
    }]}


if args.public_clients:
    # Use the existing local issuer, without creating or editing secret/config files.
    port = os.getenv("SKIFF_PORT", "28130")
    if envfile.exists():
        for line in envfile.read_text().splitlines():
            if line.startswith("SKIFF_PORT="):
                port = line.split("=", 1)[1]
                break
    if not 1024 <= int(port) <= 65535:
        raise ValueError("port must be between 1024 and 65535")
    print(json.dumps(public_clients("http://127.0.0.1:"+port), indent=2))
    raise SystemExit(0)

def network_base_dir():
    configured = os.getenv("NETWORK_BASE_DIR")
    if configured:
        return str(Path(configured).resolve())
    default = Path.home() / "Desktop/Project/core/network-base"
    return str((default if default.is_dir() else here.parent.parent.parent / "network-base").resolve())


if args.contract and not envfile.exists():
    raise SystemExit("Run render.py before regenerating the local contract")
local.mkdir(mode=0o700, exist_ok=True)
if not envfile.exists():
    env = {k: secrets.token_hex(32) for k in [
        "POSTGRES_PASSWORD", "IDENTITY_DB_PASSWORD", "SKIFF_DB_PASSWORD",
        "REDIS_PASSWORD", "IDENTITY_KEY", "PROVIDER_KEY",
        "GATEWAY_RESOURCE_SECRET", "BOT_RUNTIME_SECRET", "CONNECTOR_ENCRYPTION_KEY",
        "FILE_SEED_CLIENT_SECRET", "FILE_INTROSPECTION_CLIENT_SECRET", "FILE_AUTH_TOKEN"
    ]}
    env["NETWORK_BASE_DIR"] = network_base_dir()
    env.update(SKIFF_PORT=os.getenv("SKIFF_PORT", "28130"), SKIFF_MAIL_PORT=os.getenv("SKIFF_MAIL_PORT", "28135"))
    for k in ["SKIFF_PORT", "SKIFF_MAIL_PORT"]:
        if not 1024 <= int(env[k]) <= 65535:
            raise ValueError("ports must be between 1024 and 65535")
    fd = os.open(envfile, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write("".join(f"{k}={v}\n" for k,v in env.items()))
env = dict(line.strip().split("=", 1) for line in envfile.read_text().splitlines() if line and not line.startswith("#") and "=" in line)
if not args.contract:
    for key in ["FILE_SEED_CLIENT_SECRET","FILE_INTROSPECTION_CLIENT_SECRET","FILE_AUTH_TOKEN"]:
        if not env.get(key):
            env[key]=secrets.token_hex(32)
            with envfile.open("a") as f:f.write(key+"="+env[key]+"\n")
    if not env.get("NETWORK_BASE_DIR"):
        with envfile.open("a") as f:
            f.write("NETWORK_BASE_DIR="+network_base_dir()+"\n")
subnet = ipaddress.ip_network(os.getenv("SKIFF_BACKEND_SUBNET", env.get("SKIFF_BACKEND_SUBNET", "172.31.57.0/24")))
gateway_ip = ipaddress.ip_address(os.getenv("SKIFF_GATEWAY_IP", env.get("SKIFF_GATEWAY_IP", str(subnet.network_address+10))))
edge_ip = os.getenv("SKIFF_EDGE_IP", env.get("SKIFF_EDGE_IP", str(gateway_ip+1)))
proxy_ip = os.getenv("SKIFF_PUSH_PROXY_IP", env.get("SKIFF_PUSH_PROXY_IP", str(gateway_ip+2)))
dynamic_range = ipaddress.ip_network(os.getenv("SKIFF_BACKEND_IP_RANGE", env.get("SKIFF_BACKEND_IP_RANGE",
                             str(list(subnet.subnets(prefixlen_diff=1))[1]))))
release_gateway_ip = os.getenv("SKIFF_RELEASE_GATEWAY_IP", env.get("SKIFF_RELEASE_GATEWAY_IP", str(gateway_ip+3)))
release_service_ip = os.getenv("SKIFF_RELEASE_SERVICE_IP", env.get("SKIFF_RELEASE_SERVICE_IP", str(gateway_ip+4)))
release_file_ip = os.getenv("SKIFF_RELEASE_FILE_IP", env.get("SKIFF_RELEASE_FILE_IP", str(gateway_ip+5)))
fixed = [gateway_ip] + [ipaddress.ip_address(ip) for ip in (edge_ip, proxy_ip, release_gateway_ip, release_service_ip, release_file_ip)]
if (subnet.version != 4 or not dynamic_range.subnet_of(subnet) or len(set(fixed)) != 6
        or any(ip not in subnet or ip in dynamic_range or ip in (subnet.network_address, subnet.broadcast_address)
               for ip in fixed)):
    raise SystemExit("Gateway, edge, Core and Release services require distinct static IPv4 addresses outside the backend dynamic range")
if not args.contract:
    for key, value in {"SKIFF_BACKEND_SUBNET":str(subnet), "SKIFF_GATEWAY_IP":str(gateway_ip),
                       "SKIFF_EDGE_IP":edge_ip, "SKIFF_PUSH_PROXY_IP":proxy_ip,
                       "SKIFF_RELEASE_GATEWAY_IP":release_gateway_ip,"SKIFF_RELEASE_SERVICE_IP":release_service_ip,
                       "SKIFF_RELEASE_FILE_IP":release_file_ip,"SKIFF_BACKEND_IP_RANGE":str(dynamic_range)}.items():
        if not env.get(key):
            with envfile.open("a") as f:
                f.write(f"{key}={value}\n")
    prepare_user_avatar_env(envfile)
    prepare_event_env(envfile)
    prepare_push_env(envfile)
    prepare_release_env(envfile)
    prepare_resource_env(local, envfile)
origin = "http://127.0.0.1:" + env["SKIFF_PORT"]
resource = origin + "/api/skiff"
def dump(name, data):
    p = local / name
    p.write_text(json.dumps(data, indent=2) + "\n")
    p.chmod(0o644)  # config contains references, not secret values

if not args.contract:
    if not (local/"pi-models.json").exists():
        dump("pi-models.json", {"providers": {}})

    dump("public-clients.json", public_clients(origin))
    file_resource=origin+"/api/files"
    release_workload, release_client, release_resource_server = release_file_identity(origin)
    avatar_identity = user_avatar_identity(origin)
    verify_user_avatar_identity(avatar_identity, origin)
    dump("confidential-clients.json", {"workloads":[{"id":"wld_skiff_avatar_seed","name":"PaiCo system avatar initializer","description":"Seeds and retains protected system avatar files"},{"id":"wld_skiff_chat_attachments","name":"PaiCo chat attachments","description":"Manages private session attachments"},release_workload,*avatar_identity["workloads"]], "clients":[{
        "client_id":"skiff-gateway-resource", "name":"PaiCo Gateway",
        "client_role":"resource_server", "introspection_resources":[resource],
        "token_endpoint_auth_methods":["client_secret_basic"], "client_secret_env":"GATEWAY_RESOURCE_SECRET"
    },{
        "client_id":"skiff-avatar-seed","client_role":"workload","workload_id":"wld_skiff_avatar_seed","name":"PaiCo avatar service",
        "allowed_scopes":["file.seed"],"allowed_resources":[file_resource],"token_endpoint_auth_methods":["client_secret_basic"],"client_secret_env":"FILE_SEED_CLIENT_SECRET"
    },{
        "client_id":"skiff-chat-attachments","client_role":"workload","workload_id":"wld_skiff_chat_attachments","name":"PaiCo chat attachments",
        "allowed_scopes":["file.seed"],"allowed_resources":[file_resource],"token_endpoint_auth_methods":["client_secret_basic"],"client_secret_env":"FILE_SEED_CLIENT_SECRET"
    },{
        "client_id":"skiff-file-resource-server","client_role":"resource_server","name":"PaiCo File Platform",
        "introspection_resources":[file_resource],"token_endpoint_auth_methods":["client_secret_basic"],"client_secret_env":"FILE_INTROSPECTION_CLIENT_SECRET"
    },release_client,release_resource_server,*avatar_identity["clients"]]})
dump("gateway.json", {
    "environment":"development", "server":{"http_addr":":8080", "upstream_response_header_timeout":"10m", "max_body_bytes":22*1024*1024},
    "identity":{"base_url":"http://identity-provider:18081","introspection_path":"/oauth2/introspect",
        "resource_server_client_id":"skiff-gateway-resource","resource_server_client_secret_env":"GATEWAY_RESOURCE_SECRET",
        "cache_ttl":"1ms","negative_cache_ttl":"1ms"},
    "runtime_contract":{"file":"/etc/skiff/runtime-contract.json","gateway_group":"skiff-local"},
    "security":{"require_backend_tls":False,"allowed_upstream_cidrs":[str(subnet)],
        "trusted_proxy_cidrs":[edge_ip+"/32"],
        "allowed_upstream_dns_suffixes":["identity-provider","skiff-server","skiff-notification","skiff-resource","push-service"],
        "rate_limit":{"requests_per_second":100,"burst":200,"max_concurrent":100},
        "duplicate_request":{"max_requests":200}},
    "system_routes":[
        push_admin_route("127.0.0.1"),
        {"service":"skiff-webhook","hosts":["127.0.0.1"],"path_prefix":"/api/v1/webhooks/inbound/",
            "upstreams":["http://skiff-server:8080"],"auth_mode":"disabled","forward_access_key":False},
        {"service":"skiff-resource-admin","hosts":["127.0.0.1"],"path_prefix":"/api/v1/admin/llm","upstreams":["http://skiff-resource:8080"],"auth_mode":"disabled","forward_access_key":True},
        {"service":"skiff-admin","hosts":["127.0.0.1"],"path_prefix":"/api/v1/admin",
            "upstreams":["http://skiff-server:8080"],"auth_mode":"disabled","forward_access_key":True},
        {"service":"identity","hosts":["127.0.0.1"],"path_prefix":"/admin",
            "upstreams":["http://identity-provider:18081"],"auth_mode":"disabled","forward_access_key":True},
        {"service":"identity","hosts":["127.0.0.1"],"path_prefix":"/api/logout",
            "upstreams":["http://identity-provider:18081"],"auth_mode":"disabled","forward_access_key":True},
        {"service":"identity","hosts":["127.0.0.1"],"path_prefix":"/api/reauth",
            "upstreams":["http://identity-provider:18081"],"auth_mode":"disabled","forward_access_key":True},
        {"service":"identity","hosts":["127.0.0.1"],"path_prefix":"/api/me/personal-access-tokens",
            "upstreams":["http://identity-provider:18081"],"auth_mode":"disabled","forward_access_key":True},
        {"service":"identity","hosts":["127.0.0.1"],"path_prefix":"/oauth2",
            "upstreams":["http://identity-provider:18081"],"auth_mode":"disabled","forward_access_key":True},
        {"service":"identity","hosts":["127.0.0.1"],"path_prefix":"/identity-api","strip_prefix":True,
            "upstreams":["http://identity-provider:18081"],"auth_mode":"disabled","forward_access_key":True},
        {"service":"identity","hosts":["127.0.0.1"],"path_prefix":"/",
            "upstreams":["http://identity-provider:18081"],"auth_mode":"disabled","forward_access_key":True}
    ]
})
gateway = json.loads((local / "gateway.json").read_text())
verify_cloud_chat_admin_gateway(gateway)
verify_push_gateway(gateway, "127.0.0.1")
verify_browser_session_gateway(gateway, "127.0.0.1")
release_gateway = release_gateway_config(gateway, "127.0.0.1", edge_ip, proxy_ip, release_service_ip)
verify_release_gateway(gateway, release_gateway, "127.0.0.1", edge_ip, proxy_ip, release_service_ip)
dump("release-gateway.json", release_gateway)
verify_release_edge((here / "nginx.conf").read_text())
result = subprocess.check_output(["go","run","./server","contract"],cwd=here.parent.parent,
    env={**os.environ,"GATEWAY_HOST":"127.0.0.1","IDENTITY_ISSUER":origin})
contract = json.loads(result)
verify_user_avatar_contract(contract)
verify_reset_credits_contract(contract)
verify_connector_contract(contract)
verify_chat_queue_contract(contract)
verify_project_active_tasks_contract(contract)
verify_search_contract(contract)
verify_memory_upkeep_contract(contract)
verify_workspace_control_contract(contract)
verify_session_engine_switch_contract(contract)
verify_push_contract(contract, origin)
dump("runtime-contract.json",contract)
