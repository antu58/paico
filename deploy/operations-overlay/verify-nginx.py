#!/usr/bin/env python3
"""Exercise real Nginx path and port behavior with isolated loopback fixtures.

Only uses an existing local nginx:1.27.2-alpine image, no deployments or
external upstreams. Verifies both edge configurations and the static server.
"""
import http.client
from pathlib import Path
import ssl
import sys
import subprocess
import tempfile
import time
import uuid

DEPLOY = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(DEPLOY / "dev"))
from public_config import render_edge

HOST = "paico.example.com"
EXTRA = """server {
        listen 443 ssl;
        listen 8443 ssl;
        server_name extra.example.com;
        absolute_redirect off;
        ssl_certificate /etc/nginx/tls/fullchain.pem;
        ssl_certificate_key /etc/nginx/tls/privkey.pem;
        location = /extra-demo { return 308 /extra-demo/; }
        location /extra-demo/ { proxy_pass http://127.0.0.1:8183; }
        location / { return 404; }
    }"""
IMAGE = "nginx:1.27.2-alpine"


def command(*args):
    return subprocess.check_output(args, text=True).strip()


def port(container, inner):
    return int(command("docker", "port", container, f"{inner}/tcp").rsplit(":", 1)[1])


def request(port_number, host, path, method="GET", tls=False):
    conn = (http.client.HTTPSConnection("127.0.0.1", port_number,
                                       context=ssl._create_unverified_context(), timeout=5)
            if tls else http.client.HTTPConnection("127.0.0.1", port_number, timeout=5))
    try:
        conn.request(method, path, headers={"Host": host})
        response = conn.getresponse()
        return response.status, response.getheader("Location"), response.read(), response.getheader("Cache-Control")
    finally:
        conn.close()


def check_paths(port_number, host, tls):
    for old, new in [
        ("/operations", "/skiff/operations/"),
        ("/operations?code=fixture&state=x", "/skiff/operations/?code=fixture&state=x"),
        ("/operations/", "/skiff/operations/"),
        ("/operations/assets/a.js?q=one%20two", "/skiff/operations/assets/a.js?q=one%20two"),
        ("/operations/assets/a%20b.js?x=%2F", "/skiff/operations/assets/a%20b.js?x=%2F"),
        ("/skiff/operations?x=1", "/skiff/operations/?x=1"),
    ]:
        status, location, _, _ = request(port_number, host, old, tls=tls)
        assert (status, location) == (308, new), (old, status, location)
    assert request(port_number, host, "/skiff/operations/", tls=tls)[:3] == (200, None, b"operations fixture")
    assert request(port_number, host, "/skiff/operations/assets/a.js", tls=tls)[2:] == (
        b"export {};", "public, max-age=31536000, immutable")
    assert request(port_number, host, "/skiff/operations/config.js", tls=tls)[2:] == (b"config", "no-store")
    assert request(port_number, host, "/skiff/operations/assets/missing.js", tls=tls)[0] == 404
    assert request(port_number, host, "/skiff/operations/missing.js", tls=tls)[0] == 404


def verify(directory, dev, extra=False):
    public_host = HOST + ":8443" if extra else HOST
    directory.mkdir()
    static = directory / "html/skiff/operations"
    (static / "assets").mkdir(parents=True)
    (static / "index.html").write_text("operations fixture")
    (static / "assets/a.js").write_text("export {};")
    (static / "config.js").write_text("config")
    tls = directory / "tls"
    tls.mkdir()
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                    "-keyout", str(tls / "privkey.pem"), "-out", str(tls / "fullchain.pem"),
                    "-days", "1", "-subj", f"/CN={HOST}"],
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
    config = (render_edge("https://" + public_host, EXTRA if extra else "") if dev
              else (DEPLOY / "local/nginx.conf").read_text())
    # All upstreams stay within the single test container; never contact dev.
    for upstream, fixture in {
        "release-gateway:8080": "127.0.0.1:8184",
        "gateway:8080": "127.0.0.1:8181",
        "identity-login:8080": "127.0.0.1:8180",
        "identity-account:8080": "127.0.0.1:8180",
        "identity-web:8080": "127.0.0.1:8180",
        "skiff-web:80": "127.0.0.1:8182",
    }.items():
        config = config.replace(upstream, fixture)
    identity = (DEPLOY / "dev/identity-web-nginx.conf").read_text().split("\n", 1)[1]
    identity = identity.replace("listen 8080;", "listen 8180;")
    config = config.rstrip().rsplit("}", 1)[0] + f"""
    {identity}
    server {{ listen 8181; location = /oauth2/browser-session {{ return 200 "identity fixture"; }} }}
    server {{ listen 8182; location /skiff/ {{ return 200 "workbench fixture"; }} }}
    server {{ listen 8183; location /extra-demo/ {{ return 200 "demo fixture"; }} }}
    server {{ listen 8184;
        location /release/v1/admin/ {{ return 200 "$request_method $request_uri"; }}
        location /release/v1/public/ {{ return 200 "$request_method $request_uri"; }}
        location / {{ return 404; }}
    }}
}}
"""
    assert "@EXTRA_SERVER_BLOCKS@" not in config
    (directory / "nginx.conf").write_text(config)
    container = "skiff-operations-nginx-" + uuid.uuid4().hex[:12]
    inner_ports = [443, 8443, 8180] if dev else [8080, 8180]
    run = ["docker", "run", "--rm", "--pull=never", "-d", "--name", container]
    for inner in inner_ports:
        run += ["-p", f"127.0.0.1::{inner}"]
    run += ["-v", str(directory / "nginx.conf") + ":/etc/nginx/nginx.conf:ro",
            "-v", str(tls) + ":/etc/nginx/tls:ro",
            "-v", str(directory / "html") + ":/usr/share/nginx/html:ro", IMAGE]
    try:
        command(*run)
        edge_port = port(container, inner_ports[0])
        for attempt in range(50):
            try:
                request(edge_port, public_host if dev else "127.0.0.1", "/operations", tls=dev)
                break
            except (OSError, http.client.HTTPException):
                if attempt == 49:
                    raise
                time.sleep(.1)
        check_paths(port(container, 8180), public_host, False)
        for inner in inner_ports[:-1]:
            edge_port = port(container, inner)
            host = public_host if dev else "127.0.0.1:28130"
            check_paths(edge_port, host, dev)
            assert request(edge_port, host, "/oauth2/browser-session", method="POST", tls=dev)[2] == b"identity fixture"
            admin = "/release/v1/admin/apps/skiff/releases/r1/artifacts?filename=PaiCo.zip"
            public = "/release/v1/public/apps/skiff/check?platform=macos&arch=arm64"
            assert request(edge_port, host, admin, method="POST", tls=dev)[2] == ("POST "+admin).encode()
            assert request(edge_port, host, public, tls=dev)[2] == ("GET "+public).encode()
            assert request(edge_port, host, public, method="HEAD", tls=dev)[0] == 200
            assert request(edge_port, host, "/release/unmatched", tls=dev)[0] == 404
            if dev:
                assert request(edge_port, host, "/skiff/", tls=True)[2] == b"workbench fixture"
                assert request(edge_port, "unknown.example.com", "/skiff/", tls=True)[0] == 404
                assert request(edge_port, host, "/extra-demo/", tls=True)[0] == 404
                if extra:
                    assert request(edge_port, HOST, "/operations?x=1", tls=True)[:2] == (
                        302, f"https://{public_host}/operations?x=1")
                    other = "extra.example.com:8443"
                    assert request(edge_port, other, "/extra-demo", tls=True)[:2] == (308, "/extra-demo/")
                    assert request(edge_port, other, "/extra-demo/", tls=True)[2] == b"demo fixture"
                    assert request(edge_port, other, "/skiff/operations/", tls=True)[0] == 404
                    assert request(edge_port, other, public, tls=True)[0] == 404
                else:
                    assert request(edge_port, "extra.example.com", "/extra-demo/", tls=True)[0] == 404
        print("PASS:", public_host if dev else "local edge", "+ static server")
    finally:
        subprocess.run(["docker", "rm", "-f", container], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="skiff-operations-nginx-") as temp:
        verify(Path(temp) / "dev", True)
        verify(Path(temp) / "extra", True, extra=True)
        verify(Path(temp) / "local", False)
