"""Compare the running Core export with the contract mounted inside Gateway."""
import json
import subprocess
import sys


def operations(contract):
    result = {}
    for route in contract["business_routes"]:
        for op in route["operations"]:
            key = (op["method"], op["path_template"], op["operation_id"])
            if key in result:
                raise SystemExit("Duplicate operation: " + " ".join(key))
            result[key] = (route["service"], route["path_prefix"], route["upstreams"],
                           route.get("strip_prefix", False), op["security"])
    return result


def verify(core, mounted):
    expected, actual = operations(core), operations(mounted)
    if ("POST", "/api/v1/nodes/{nodeId}/tools/{tool}/{operation}", "manageDeviceTool") not in expected:
        raise SystemExit("Core export missing manageDeviceTool")
    drift = [key for key, value in expected.items() if actual.get(key) != value]
    if drift:
        raise SystemExit("Missing or changed Gateway operations:\n" + "\n".join(" ".join(key) for key in drift))
    print(f"PASS: {len(expected)} Core operations, zero missing or changed in Gateway")


def running(core_id, gateway_id):
    def read(container, *args):
        if not container or container.startswith("-") or any(c.isspace() for c in container):
            raise SystemExit("Expected one running container per service")
        return json.loads(subprocess.check_output(["docker", "exec", container, *args]))

    core = read(core_id, "/usr/local/bin/skiff-server", "contract")
    config = read(gateway_id, "cat", "/etc/skiff/gateway.json")["runtime_contract"]
    if config["file"] != "/etc/skiff/runtime-contract.json":
        raise SystemExit("Unexpected Gateway contract mount")
    mounted = read(gateway_id, "cat", config["file"])
    if mounted["gateway_group"] != config["gateway_group"]:
        raise SystemExit("Gateway contract group mismatch")
    verify(core, mounted)


if __name__ == "__main__":
    if len(sys.argv) != 3:
        raise SystemExit("usage: verify_gateway_contract.py CORE_CONTAINER GATEWAY_CONTAINER")
    running(*sys.argv[1:])
