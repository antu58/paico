#!/usr/bin/env python3
"""Prepare isolated dev configuration without logging secret values."""
import argparse
import json
import os
from pathlib import Path
import secrets
import stat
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
from urllib.parse import urlparse
from public_config import public_origin, render_edge

here = Path(__file__).resolve().parent
parser = argparse.ArgumentParser()
mode = parser.add_mutually_exclusive_group()
mode.add_argument("--contract", action="store_true")
mode.add_argument("--public-clients", action="store_true", help="print public client configuration without writing any files")
args = parser.parse_args()
private = Path(os.environ.get("SKIFF_SECRETS_DIR", str(Path.home() / "services/skiff/secrets"))).resolve()
envfile = private / ".env"
origin = public_origin()
host = urlparse(origin).hostname
resource = origin + "/api/skiff"
file_resource = origin + "/api/files"
network_base = Path(os.environ.get("NETWORK_BASE_DIR", str(private.parent / "network-base"))).resolve()

generated = private.parent / "generated"

def dump_generated(name, data):
    generated.mkdir(mode=0o755, parents=True, exist_ok=True)
    path = generated / name
    path.write_text(json.dumps(data, indent=2) + "\n")
    path.chmod(0o644) # public configuration and environment references only

# The built-in identity-account-frontend callback is registered by
# IDENTITY_ADDITIONAL_ACCOUNT_FRONTEND_URLS in Compose, derived from origin
# + "/skiff/operations/". The Skiff public clients retain /skiff/callback only.
def public_clients():
    return {"clients":[{
        "client_id":cid, "name":"PaiCo",
        "redirect_uris":[origin+"/skiff/callback"],
        "allow_account_center_self_service":True,
        "allowed_scopes":["openid","profile","skiff.access","account:read","account:write"],
        "allowed_resources":[resource],"allowed_login_ways":["self"],
        "session_idle_timeout_seconds":2592000,
        "grant_types":["authorization_code","refresh_token","urn:identity:params:oauth:grant-type:personal_access_token"]
    } for cid in ["skiff-client","skiff-local-cli"]]}


if args.public_clients:
    print(json.dumps(public_clients(), indent=2))
    raise SystemExit(0)

attachment_workload = {"id":"wld_skiff_chat_attachments","name":"PaiCo chat attachments","description":"Manages private session attachments"}
attachment_client = {
    "client_id":"skiff-chat-attachments","client_role":"workload","workload_id":"wld_skiff_chat_attachments","name":"PaiCo chat attachments",
    "allowed_scopes":["file.seed"],"allowed_resources":[file_resource],"token_endpoint_auth_methods":["client_secret_basic"],"client_secret_env":"FILE_SEED_CLIENT_SECRET"
}

# Explicit identity account routes coexist with Skiff business routes.
identity_paths = ["/api/me/personal-access-tokens", "/api/me/contact-changes", "/api/me/deletion", "/api/me/verification-codes", "/api/me/email", "/api/me/phone", "/api/logout", "/api/sessions", "/api/login-history", "/api/reauth", "/api/capabilities", "/admin", "/oauth2", "/.well-known", "/login"]
def identity_route(prefix, strip=False):
    return {"service":"identity","hosts":[host],"path_prefix":prefix,"strip_prefix":strip,
            "upstreams":["http://identity-provider:18081"],"auth_mode":"disabled","forward_access_key":True}

release_workload, release_client, release_resource_server = release_file_identity(origin)
avatar_identity = user_avatar_identity(origin)
verify_user_avatar_identity(avatar_identity, origin)

def render_public_gateway():
    verify_release_edge((here / "nginx.conf.tmpl").read_text())
    dump_generated("gateway.json", {
        "environment":"development","server":{"http_addr":":8080","upstream_response_header_timeout":"10m","max_body_bytes":22*1024*1024},
        "identity":{"base_url":"http://identity-provider:18081","introspection_path":"/oauth2/introspect",
            "resource_server_client_id":"skiff-gateway-resource","resource_server_client_secret_env":"GATEWAY_RESOURCE_SECRET",
            "cache_ttl":"1ms","negative_cache_ttl":"1ms"},
        "runtime_contract":{"file":"/etc/skiff/runtime-contract.json","gateway_group":"skiff-dev"},
        "security":{"require_backend_tls":False,"allowed_upstream_cidrs":["172.31.57.0/24"],
            "allowed_upstream_dns_suffixes":["identity-provider","skiff-server","skiff-notification","skiff-resource","push-service"],
            "trusted_proxy_cidrs":["172.31.57.11/32"],"rate_limit":{"requests_per_second":100,"burst":200,"max_concurrent":100},
            "duplicate_request":{"max_requests":200}},
        "system_routes":[push_admin_route(host),{"service":"skiff-webhook","hosts":[host],"path_prefix":"/api/v1/webhooks/inbound/","upstreams":["http://skiff-server:8080"],"auth_mode":"disabled","forward_access_key":False},{"service":"skiff-resource-admin","hosts":[host],"path_prefix":"/api/v1/admin/llm","upstreams":["http://skiff-resource:8080"],"auth_mode":"disabled","forward_access_key":True},{"service":"skiff-admin","hosts":[host],"path_prefix":"/api/v1/admin","upstreams":["http://skiff-server:8080"],"auth_mode":"disabled","forward_access_key":True}]+[identity_route(path) for path in identity_paths]+[identity_route("/identity-api", True),identity_route("/")]
    })
    gateway = json.loads((generated / "gateway.json").read_text())
    verify_cloud_chat_admin_gateway(gateway)
    verify_push_gateway(gateway, host)
    verify_browser_session_gateway(gateway, host)
    release_gateway = release_gateway_config(gateway, host, "172.31.57.11", "172.31.57.12", "172.31.57.14")
    verify_release_gateway(gateway, release_gateway, host, "172.31.57.11", "172.31.57.12", "172.31.57.14")
    dump_generated("release-gateway.json", release_gateway)
    dump_generated("attachment-client.json", {"workloads":[attachment_workload],"clients":[attachment_client]})
    dump_generated("user-avatar-clients.json", avatar_identity)

if args.contract:
    # Regenerate the public operation contract outside secrets; an incremental
    # deployment must not rewrite any existing private material.
    render_public_gateway()
    result = subprocess.check_output(["docker", "run", "--rm", "--network", "none", "-e", "GATEWAY_HOST="+host, "-e", "IDENTITY_ISSUER="+origin, os.environ.get("SKIFF_DEV_SERVER_IMAGE", "skiff-dev-server:local"), "contract"])
    contract = json.loads(result)
    verify_user_avatar_contract(contract)
    verify_reset_credits_contract(contract)
    contract["gateway_group"] = "skiff-dev"
    verify_connector_contract(contract)
    verify_chat_queue_contract(contract)
    verify_project_active_tasks_contract(contract)
    verify_search_contract(contract)
    verify_memory_upkeep_contract(contract)
    verify_workspace_control_contract(contract)
    verify_session_engine_switch_contract(contract)
    verify_push_contract(contract, origin)
    dump_generated("runtime-contract.json", contract)
    raise SystemExit(0)

private.mkdir(mode=0o700, parents=True, exist_ok=True)
if stat.S_IMODE(private.stat().st_mode) != 0o700:
    raise SystemExit("Secrets directory must have mode 0700")

def dump(name, data):
    path = private / name
    path.write_text(json.dumps(data, indent=2) + "\n")
    path.chmod(0o644) # only public configuration and env references; parent 0700

if not envfile.exists():
    admin = os.environ.get("IDENTITY_BOOTSTRAP_ADMIN_IDENTIFIER", "").strip()
    if not admin:
        raise SystemExit("Set IDENTITY_BOOTSTRAP_ADMIN_IDENTIFIER to an authorized administrator email or phone")
    if any(c in admin for c in "\r\n\x27\x22#&$"):
        raise SystemExit("Invalid administrator identifier")
    keys = ["POSTGRES_PASSWORD", "IDENTITY_DB_PASSWORD", "SKIFF_DB_PASSWORD", "REDIS_PASSWORD", "IDENTITY_KEY", "PROVIDER_KEY", "GATEWAY_RESOURCE_SECRET", "BOT_RUNTIME_SECRET", "CONNECTOR_ENCRYPTION_KEY", "FILE_SEED_CLIENT_SECRET", "FILE_INTROSPECTION_CLIENT_SECRET", "FILE_AUTH_TOKEN"]
    env = {k: secrets.token_hex(32) for k in keys}
    env.update(SKIFF_PUBLIC_ORIGIN=origin, SKIFF_SECRETS_DIR=str(private), NETWORK_BASE_DIR=str(network_base), IDENTITY_BOOTSTRAP_ADMIN_IDENTIFIER=admin)
    fd = os.open(envfile, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write("".join(f"{k}={v}\n" for k, v in env.items()))
else:
    if stat.S_IMODE(envfile.stat().st_mode) != 0o600:
        raise SystemExit("Existing .env must have mode 0600")
    # Existing deployment identity/issuer must not silently change.
    persisted = dict(line.split("=",1) for line in envfile.read_text().splitlines() if "=" in line and not line.startswith("#"))
    if persisted.get("SKIFF_PUBLIC_ORIGIN") != origin or persisted.get("SKIFF_SECRETS_DIR") != str(private) or persisted.get("NETWORK_BASE_DIR") != str(network_base):
        raise SystemExit("Existing deployment origin or paths differ; migrate explicitly")
for name in ["tls/fullchain.pem", "tls/privkey.pem", "notify-channels.env", "pi-llm.env", "pi-models.json"]:
    p = private / name
    if not p.is_file() or not p.stat().st_size:
        raise SystemExit(f"Missing required private material: {name}")
    if stat.S_IMODE(p.stat().st_mode) != 0o600:
        raise SystemExit(f"Private material must have mode 0600: {name}")
if stat.S_IMODE((private / "tls").stat().st_mode) != 0o700:
    raise SystemExit("TLS directory must have mode 0700")
prepare_user_avatar_env(envfile)
prepare_event_env(envfile)
prepare_push_env(envfile)
prepare_release_env(envfile)
prepare_resource_env(private, envfile)
dump("public-clients.json", public_clients())
dump("confidential-clients.json", {"workloads":[{"id":"wld_skiff_avatar_seed","name":"PaiCo system avatar initializer","description":"Seeds and retains protected system avatar files"},attachment_workload,release_workload,*avatar_identity["workloads"]], "clients":[{
    "client_id":"skiff-gateway-resource", "name":"PaiCo Gateway",
    "client_role":"resource_server", "introspection_resources":[resource],
    "token_endpoint_auth_methods":["client_secret_basic"], "client_secret_env":"GATEWAY_RESOURCE_SECRET"
},{
    "client_id":"skiff-avatar-seed","client_role":"workload","workload_id":"wld_skiff_avatar_seed","name":"PaiCo avatar service",
    "allowed_scopes":["file.seed"],"allowed_resources":[file_resource],"token_endpoint_auth_methods":["client_secret_basic"],"client_secret_env":"FILE_SEED_CLIENT_SECRET"
},{
    "client_id":"skiff-file-resource-server","client_role":"resource_server","name":"PaiCo File Platform",
    "introspection_resources":[file_resource],"token_endpoint_auth_methods":["client_secret_basic"],"client_secret_env":"FILE_INTROSPECTION_CLIENT_SECRET"
},attachment_client,release_client,release_resource_server,*avatar_identity["clients"]]})

render_public_gateway()
extra = here / "nginx.extra.conf"
nginx = render_edge(origin, extra.read_text(encoding="utf-8") if extra.is_file() else "")
verify_release_edge(nginx)
(private/"nginx.conf").write_text(nginx)
(private/"nginx.conf").chmod(0o644)
