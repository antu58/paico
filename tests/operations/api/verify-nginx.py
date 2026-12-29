#!/usr/bin/env python3
"""Exercise real Nginx path and port behavior with isolated loopback fixtures.

Builds the Web image and uses a local nginx:1.27.2-alpine edge; no deployments or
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

DEPLOY = Path(__file__).resolve().parents[3] / "deploy"
sys.path.insert(0, str(DEPLOY / "dev"))
from public_config import render_edge
from web_image import FIRST, PNG, extract_site

NOT_FOUND = (DEPLOY.parent / "apps/web/public/404.html").read_bytes()
RIVER = {p.name: p.read_bytes() for p in (DEPLOY.parent / "apps/web/public/river").glob("*.svg")}
EDITOR = (DEPLOY.parent / "packages/jelly-avatar/editor.html").read_bytes()
MISSING = (404, None, NOT_FOUND, "no-store")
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


def request(port_number, host, path, method="GET", tls=False, role="guest", accept="*/*", payload=None):
    conn = (http.client.HTTPSConnection("127.0.0.1", port_number,
                                       context=ssl._create_unverified_context(), timeout=5)
            if tls else http.client.HTTPConnection("127.0.0.1", port_number, timeout=5))
    try:
        conn.request(method, path, body=payload, headers={"Host": host, "Accept": accept, "Cookie": "fixture=" + role})
        response = conn.getresponse()
        assert "/" not in response.getheader("Server", "")
        body = response.read()
        if path == FIRST:
            assert response.getheader("Content-Type") == "image/png"
        if body == b"canvas":
            assert not response.getheader("Set-Cookie")
            assert response.getheader("Content-Security-Policy") == "default-src 'none'; sandbox"
        if body == NOT_FOUND:
            assert response.status == 404
            assert response.getheader("Content-Type", "").startswith("text/html")
            assert response.getheader("Referrer-Policy") == "no-referrer", (host, path)
            assert response.getheader("X-Content-Type-Options") == "nosniff"
        return response.status, response.getheader("Location"), body, response.getheader("Cache-Control")
    finally:
        conn.close()


def check_paths(port_number, host, tls, index):
    for path in ("/", "/callback", "/skiff/callback"):
        assert request(port_number, host, path, tls=tls)[:3] == (200, None, index)
    for path in ("/skiff", "/skiff/"):
        assert request(port_number, host, path + "?x=1", tls=tls)[:2] == (308, "/?x=1")
    assert request(port_number, host, "/jelly-avatar/editor.html", tls=tls)[:3] == (200, None, EDITOR)
    assert request(port_number, host, FIRST, tls=tls)[:3] == (200, None, PNG)
    assert len(RIVER) == 10
    for name, svg in RIVER.items():
        assert request(port_number, host, "/river/" + name, tls=tls)[:3] == (200, None, svg), name
    for path in ("/nonexistent", "/404.html", "/assets/missing.js", "/_internal/ops-auth",
                 "/download", "/internal/", "/river/other.svg", "/river/call-light.svg/", "/jelly-avatar/", "/jelly-avatar/other.html", "/jelly-avatar/other.png", "/jelly-avatar/editor.html/"):
        assert request(port_number, host, path, tls=tls) == MISSING, path
    for path in ("/nonexistent", "/operations"):
        assert request(port_number, host, path, method="HEAD", tls=tls) == (404, None, b"", "no-store")
    assert request(port_number, host, "/api/missing", tls=tls, accept="text/html") == MISSING
    assert request(port_number, host, "/api/missing", tls=tls)[:3] == (404, None, b"{}")
    path = "/api/v1/message-resources/canvas-fixture/versions/1/canvas"
    for method in ("GET", "PUT"):
        assert request(port_number, host, path, method, tls) == (200, None, b"canvas", "private, no-store")
    assert request(port_number, host, path, "PUT", tls, payload=b"x"*16385)[0] == 413
    path = "/api/v1/mcp-servers/private-session-fixture"
    payload = b"private-directory-fixture".ljust(16384, b"x")
    assert request(port_number, host, path, "POST", tls, payload=payload) == (200, None, b"identity fixture", "no-store")
    status, _, _, cache = request(port_number, host, path, "POST", tls, payload=payload+b"x")
    assert (status, cache) == (413, "no-store")
    for prefix in ("/operations", "/skiff/operations"):
        for suffix in ("", "/", "/nested/deeper/", "/nested/asset.js", "/?code=fixture"):
            for role in ("guest", "user"):
                assert request(port_number, host, prefix + suffix, tls=tls, role=role) == MISSING, (prefix, suffix, role)
        status, location, _, cache = request(port_number, host, prefix + "?x=1", tls=tls, role="admin")
        assert (status, location, cache) == (308, "/operations/?x=1", "no-store")
        assert request(port_number, host, prefix + "/missing.js", tls=tls, role="admin")[0] == 404
    for path in ("/_internal/ops-auth", "/internal/admin-session", "/identity-api/internal/admin-session"):
        assert request(port_number, host, path, tls=tls, role="admin")[0] == 404
    assert request(port_number, host, "/operations/", tls=tls, role="admin")[:3] == (200, None, index)
    assert request(port_number, host, "/assets/a.js", tls=tls)[2:] == (
        b"export {};", "public, max-age=31536000, immutable")
    assert request(port_number, host, "/login/?login_challenge=fixture", tls=tls)[2:] == (index, "no-store")
    assert request(port_number, host, "/account/", tls=tls)[:2] == (302, "/#account")
    for api in ("/login", "/login/codes", "/admin/users", "/push/v1/admin/apps", "/api/me",
                "/ws/", "/file/", "/v1/", "/identity-api/api/me", "/__gateway/readyz"):
        assert request(port_number, host, api, method="POST", tls=tls)[2] == b"identity fixture"


def verify(directory, dev, site, extra=False):
    public_host = HOST + ":8443" if extra else HOST
    directory.mkdir()
    index = (site / "index.html").read_bytes()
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
        "gateway:8080": "127.0.0.1:8181",
        "skiff-web:80": "127.0.0.1:8180",
        "identity-provider:18082": "127.0.0.1:8182",
    }.items():
        config = config.replace(upstream, fixture)
    identity = (DEPLOY / "dev/web-nginx.conf").read_text().split("\n", 1)[1]
    identity = identity.replace("listen 80;", "listen 8180; include /etc/nginx/mime.types;")
    config = config.rstrip().rsplit("}", 1)[0] + f"""
    {identity}
    server {{ listen 8181; access_log off;
        location ~ ^/(?:nonexistent|api/missing|extra-demo/|download$|river/|(?:identity-api/)?internal/) {{
            default_type application/json;
            return 404 "{{}}";
        }}
        location ^~ /api/v1/message-resources/ {{
            add_header Location /no-redirect;
            add_header Set-Cookie "fixture=forbidden";
            add_header Content-Security-Policy "default-src 'none'; sandbox";
            add_header Cache-Control "private, no-store";
            return 200 "canvas";
        }}
        location / {{ return 200 "identity fixture"; }}
    }}
    server {{ listen 8182; location = /internal/admin-session {{
        if ($cookie_fixture = admin) {{ return 204; }}
        if ($cookie_fixture = user) {{ return 403; }}
        return 401;
    }} }}
    server {{ listen 8183; location /extra-demo/ {{ return 200 "demo fixture"; }} }}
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
            "-v", str(site) + ":/usr/share/nginx/html:ro", IMAGE]
    try:
        command(*run)
        command("docker", "exec", container, "nginx", "-t")
        edge_port = port(container, inner_ports[0])
        for attempt in range(50):
            try:
                request(edge_port, public_host if dev else "127.0.0.1", "/operations", tls=dev)
                break
            except (OSError, http.client.HTTPException):
                if attempt == 49:
                    raise
                time.sleep(.1)
        assert request(port(container, 8180), public_host, "/operations/")[2] == index
        for inner in inner_ports[:-1]:
            edge_port = port(container, inner)
            host = public_host if dev else "127.0.0.1:28130"
            check_paths(edge_port, host, dev, index)
            assert request(edge_port, host, "/oauth2/browser-session", method="POST", tls=dev)[2] == b"identity fixture"
            if dev:
                assert request(edge_port, host, "/", tls=True)[2] == index
                assert request(edge_port, "unknown.example.com", "/skiff/", tls=True) == MISSING
                assert request(edge_port, host, "/extra-demo/", tls=True)[0] == 404
                if extra:
                    for path in ("/operations?x=1", "/skiff/operations/", "/nonexistent"):
                        assert request(edge_port, HOST, path, tls=True) == MISSING
                    for path in ("/?x=1", "/login/", "/callback", "/skiff/callback", "/api/me"):
                        assert request(edge_port, HOST, path, tls=True)[:2] == (302, f"https://{public_host}{path}")
                    assert request(edge_port, HOST, "/api/v1/mcp-servers", "POST", tls=True) == MISSING
                    assert request(edge_port, HOST, "/api/v1/message-resources/m/versions/1/canvas", "PUT", tls=True) == MISSING
                    other = "extra.example.com:8443"
                    assert request(edge_port, other, "/extra-demo", tls=True)[:2] == (308, "/extra-demo/")
                    assert request(edge_port, other, "/extra-demo/", tls=True)[2] == b"demo fixture"
                    assert request(edge_port, other, "/skiff/operations/", tls=True)[0] == 404
                    assert request(edge_port, other, "/login/", tls=True)[0] == 404
                else:
                    assert request(edge_port, "extra.example.com", "/extra-demo/", tls=True)[0] == 404
        logs = subprocess.check_output(["docker", "logs", container], stderr=subprocess.STDOUT)
        assert b"private-session-fixture" not in logs and b"private-directory-fixture" not in logs
        print("PASS:", public_host if dev else "local edge", "+ static server, first-pai.png 200 image/png, sibling 404")
    finally:
        subprocess.run(["docker", "rm", "-f", container], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="skiff-operations-nginx-") as temp:
        site = Path(temp) / "site"
        extract_site(site, "deploy/dev/web.Dockerfile")
        (site / "assets/a.js").write_text("export {};")
        (site / "jelly-avatar/other.png").write_text("not public")
        (site / "jelly-avatar/other.html").write_text("not public")
        (site / "river/other.svg").write_text("not public")
        verify(Path(temp) / "dev", True, site)
        verify(Path(temp) / "extra", True, site, extra=True)
        verify(Path(temp) / "local", False, site)
