"""Run an isolated development upstream and register it via the operations API."""
import contextlib
import secrets
import subprocess

from register_user import admin_client


@contextlib.contextmanager
def managed_model(compose, provider, model, port, source):
    def container(service):
        return subprocess.check_output(compose + ["ps", "-q", service], text=True).strip()

    runtime_image = subprocess.check_output(
        ["docker", "inspect", "--format", "{{.Config.Image}}", container("skiff-bot-runtime")], text=True
    ).strip()
    name = "skiff-test-model-" + secrets.token_hex(5)
    # The development upstream shares Resource's loopback interface.
    args = ["docker", "run", "--rm", "-i", "--name", name, "--network",
            "container:" + container("skiff-resource"), "--entrypoint", "node",
            runtime_image, "--input-type=module", "-"]
    admin = admin_client()
    api = "/api/v1/admin/llm"
    config = admin.request(api + "/config")
    previous = next((m["id"] for m in config["models"] if m["is_default"]), None)
    assert all(p["slug"] != provider for p in config["providers"]), "fixture provider already exists"
    with contextlib.ExitStack() as cleanup, subprocess.Popen(
        args, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True
    ) as process:
        try:
            process.stdin.write(source)
            process.stdin.close()
            assert process.stdout.readline().startswith("READY "), "test upstream did not start"
            p = admin.request(api + "/providers", "POST", {
                "slug": provider, "base_url": f"http://127.0.0.1:{port}/v1", "api_key": "fixture-only"
            }, 201)
            if previous:
                cleanup.callback(admin.request, api + "/models/" + previous, "PATCH", {"is_default": True})
            cleanup.callback(admin.request, api + "/providers/" + p["id"], "DELETE", expected=204)
            admin.request(api + "/models", "POST", {
                "provider_id": p["id"], "upstream_id": model, "is_default": True
            }, 201)
            yield
        finally:
            subprocess.run(["docker", "rm", "-f", name], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
