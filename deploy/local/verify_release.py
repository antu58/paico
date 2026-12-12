#!/usr/bin/env python3
"""Exercise the real release routes in an isolated disposable local stack."""
import argparse
import hashlib
import http.client
import json
import tempfile
import urllib.parse
import uuid

from login import API, Client, login
from register_user import admin_client, register


def upload(admin, path, size, multipart):
    """Generate and stream a fixture, with an exact Content-Length."""
    boundary = "release-check-" + uuid.uuid4().hex
    filename = "PaiCo-fixture.zip"
    prefix = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{filename}\"\r\n"
              "Content-Type: application/zip\r\n\r\n").encode() if multipart else b""
    suffix = f"\r\n--{boundary}--\r\n".encode() if multipart else b""
    digest = hashlib.sha256()
    chunk = bytes(range(256)) * 4096
    with tempfile.TemporaryFile() as body:
        body.write(prefix)
        for offset in range(0, size, len(chunk)):
            data = chunk[:min(len(chunk), size-offset)]
            body.write(data)
            digest.update(data)
        body.write(suffix)
        body.seek(0)
        conn = http.client.HTTPConnection(urllib.parse.urlsplit(API).netloc, timeout=1800)
        try:
            conn.request("POST", path + ("" if multipart else "?filename=" + filename + "&kind=zip"),
                         body=body, headers={
                             "Authorization": "Bearer " + admin.token,
                             "Content-Type": f"multipart/form-data; boundary={boundary}" if multipart else "application/octet-stream",
                             "Content-Length": str(size + len(prefix) + len(suffix)),
                         })
            response = conn.getresponse()
            result = response.read()
            assert response.status == 201, f"upload HTTP {response.status}: {result[:500]!r}"
            artifact = json.loads(result)["artifact"]
        finally:
            conn.close()
    assert artifact["size_bytes"] == size and artifact["sha256"] == digest.hexdigest()
    return artifact, digest.hexdigest()


def range_download(artifact, expected_digest):
    url = urllib.parse.urlsplit(artifact["download_url"])
    assert url.scheme == "http" and url.netloc == urllib.parse.urlsplit(API).netloc
    path = url.path + ("?" + url.query if url.query else "")
    size = artifact["size_bytes"]
    conn = http.client.HTTPConnection(url.netloc, timeout=600)
    try:
        conn.request("HEAD", path)
        response = conn.getresponse()
        assert response.status == 200 and int(response.getheader("Content-Length")) == size
        assert response.read() == b""
        digest = hashlib.sha256()
        for start, end in ((0, size//2-1), (size//2, size-1)):
            conn.request("GET", path, headers={"Range": f"bytes={start}-{end}"})
            response = conn.getresponse()
            assert response.status == 206
            assert response.getheader("Content-Range") == f"bytes {start}-{end}/{size}"
            count = 0
            while chunk := response.read(1 << 20):
                digest.update(chunk)
                count += len(chunk)
            assert count == end-start+1
        assert digest.hexdigest() == expected_digest
    finally:
        conn.close()
    return path


def main(size_mib):
    path = "/release/v1/admin/apps"
    anonymous = Client()
    anonymous.request(path, expected=401)
    admin = admin_client(redirect=API+"/skiff/operations/")
    app = admin.request(path+"/skiff")["app"]
    assert app["name"] == "派派协作（PaiCo）" and app["default_channel"] == "stable" and app["public_enabled"]
    email = f"release-check-{uuid.uuid4().hex[:10]}@skiff.test"
    register(email)
    ordinary = login(email, client_id="identity-account-frontend", redirect=API+"/account/",
                     scope="openid profile account:read account:write", resource=None)
    ordinary.request(path, expected=403)
    print("PASS: preconfigured skiff, anonymous 401, ordinary account 403", flush=True)

    app_id = "release-check-"+uuid.uuid4().hex[:10]
    app_path = path+"/"+app_id
    public_path = "/release/v1/public/apps/"+app_id
    check_path = public_path+"/check?platform=macos&arch=arm64&channel=stable&current_version=1.0.0&current_build=0"
    admin.request(path,"POST",{"app_id":app_id,"name":"Release fixture","default_channel":"stable","public_enabled":True},expected=201)
    try:
        assert admin.request(app_path)["app"]["app_id"] == app_id
        assert anonymous.request(check_path)["latest"] is None
        prior_id = None
        for version, size, multipart in (("1.1.0", 23<<20, False), ("1.2.0", size_mib<<20, True)):
            release = admin.request(app_path+"/releases","POST",{
                "version":version,"build_number":1,"platform":"macos","arch":"universal","channel":"stable",
                "release_notes":"Local disposable fixture","force_update":False
            },expected=201)["release"]
            release_path = app_path+"/releases/"+release["id"]
            assert release["status"] == "draft"
            artifact, digest = upload(admin,release_path+"/artifacts",size,multipart)
            anonymous.request(public_path+"/artifacts/"+artifact["id"]+"/download",expected=404)
            assert admin.request(release_path+"/publish","POST")["release"]["status"] == "published"
            latest = anonymous.request(check_path)
            assert latest["has_update"] and latest["latest"]["release_id"] == release["id"]
            public_artifact = latest["latest"]["artifacts"][0]
            assert not ({"file_id","batch_id","file_upload_id","storage_backend"} & public_artifact.keys())
            download_path = range_download(public_artifact,digest)
            print(f"PASS: {version} {'multipart' if multipart else 'raw'} {size>>20} MiB, publish, anonymous HEAD and two Range downloads SHA-256",flush=True)
            if prior_id is None:
                prior_id = release["id"]
        assert admin.request(release_path+"/yank","POST")["release"]["status"] == "yanked"
        anonymous.request(download_path,expected=404)
        rolled_back = anonymous.request(check_path)
        assert rolled_back["latest"]["release_id"] == prior_id
        newer = anonymous.request(check_path.replace("current_version=1.0.0","current_version=1.2.0"))
        assert not newer["has_update"]
        print("PASS: yank, anonymous download denied, rollback and no forced downgrade",flush=True)
    finally:
        admin.request(app_path,"DELETE",expected=204)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--size-mib",type=int,default=110,help="multipart fixture size; default verifies a 100+ MiB upload")
    args = parser.parse_args()
    if not 1 <= args.size_mib <= 1024:
        parser.error("size must be 1–1024 MiB")
    main(args.size_mib)
