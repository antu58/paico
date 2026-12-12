"""Private account-avatar workload registrations and directory-read secret."""
import fcntl
import secrets


def prepare_user_avatar_env(envfile):
    with envfile.open("r+") as output:
        fcntl.flock(output, fcntl.LOCK_EX)
        original = output.read()
        entries = dict(line.split("=", 1) for line in original.splitlines()
                       if "=" in line and not line.startswith("#"))
        if not entries.get("USER_AVATAR_DIRECTORY_CLIENT_SECRET"):
            if original and not original.endswith("\n"):
                output.write("\n")
            output.write("USER_AVATAR_DIRECTORY_CLIENT_SECRET=" + secrets.token_hex(32) + "\n")


def user_avatar_identity(origin):
    return {
        "workloads": [
            {"id": "wld_skiff_user_avatars", "name": "PaiCo user avatars", "description": "Manages private account avatar files"},
            {"id": "wld_skiff_user_avatar_directory", "name": "PaiCo avatar lifecycle", "description": "Checks existence of retained avatar owners"},
        ],
        "clients": [
            {"client_id": "skiff-user-avatars", "client_role": "workload", "workload_id": "wld_skiff_user_avatars",
             "name": "PaiCo user avatars", "allowed_scopes": ["file.seed"], "allowed_resources": [origin + "/api/files"],
             "token_endpoint_auth_methods": ["client_secret_basic"], "client_secret_env": "FILE_SEED_CLIENT_SECRET"},
            {"client_id": "skiff-user-avatar-directory", "client_role": "workload", "workload_id": "wld_skiff_user_avatar_directory",
             "name": "PaiCo avatar lifecycle", "allowed_scopes": ["identity.directory.read"], "allowed_resources": [origin + "/api/directory"],
             "token_endpoint_auth_methods": ["client_secret_basic"], "client_secret_env": "USER_AVATAR_DIRECTORY_CLIENT_SECRET"},
        ],
    }
