"""Persist independent Release service credentials for new and existing deployments."""
import fcntl
import secrets

def prepare_release_env(envfile):
    envfile.chmod(0o600)
    with envfile.open("r+") as output:
        fcntl.flock(output, fcntl.LOCK_EX)
        original = output.read()
        existing = dict(line.split("=", 1) for line in original.splitlines()
                        if "=" in line and not line.startswith("#"))
        missing = [key for key in ("RELEASE_DB_PASSWORD", "RELEASE_SKIFF_SERVICE_TOKEN", "RELEASE_FILE_CLIENT_SECRET",
                                    "RELEASE_FILE_INTROSPECTION_SECRET", "RELEASE_FILE_AUTH_TOKEN")
                   if not existing.get(key)]
        if missing and original and not original.endswith("\n"):
            output.write("\n")
        for key in missing:
            output.write(f"{key}={secrets.token_hex(32)}\n")


def release_file_identity(origin):
    resource = origin + "/api/release-files"
    workload = {"id":"wld_skiff_release_platform", "name":"PaiCo release files",
                "description":"Manages files in the dedicated release-platform store"}
    client = {"client_id":"skiff-release-platform", "client_role":"workload",
              "workload_id":workload["id"], "name":workload["name"],
              "allowed_scopes":["file.seed"], "allowed_resources":[resource],
              "token_endpoint_auth_methods":["client_secret_basic"],
              "client_secret_env":"RELEASE_FILE_CLIENT_SECRET"}
    resource_server = {"client_id":"skiff-release-file-resource-server",
                       "client_role":"resource_server","name":"PaiCo release File Platform",
                       "introspection_resources":[resource],"token_endpoint_auth_methods":["client_secret_basic"],
                       "client_secret_env":"RELEASE_FILE_INTROSPECTION_SECRET"}
    return workload, client, resource_server
