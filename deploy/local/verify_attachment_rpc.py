#!/usr/bin/env python3
"""Real Pi Docker RPC multimodal test using a private disposable provider.

Builds the actual runtime image unless SKIFF_ATTACHMENT_RPC_IMAGE names a
previously built image. Never uses or rewrites any running stack's secrets,
catalog, workspace volume or model credentials.
"""
import base64
import json
import os
from pathlib import Path
import secrets
import subprocess
import struct
import zlib
import tempfile
import time
import urllib.error
import urllib.request

HERE = Path(__file__).resolve().parent
PNG = "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAFElEQVR4nGP4z8DAAMIM////ZwAAHu8E/KPItPcAAAAASUVORK5CYII="
TEXT = "attachment-document-marker: 橙色按钮"
IMAGE = {"type": "image", "mimeType": "image/png", "data": PNG}
OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def docker(*args, quiet=False):
    return subprocess.run(["docker", *args], check=True, text=True,
                          stdout=subprocess.PIPE if quiet else None).stdout


def request(url, body=None, expected=200, token=None):
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    data = json.dumps(body, ensure_ascii=False).encode() if body is not None else None
    try:
        with OPENER.open(urllib.request.Request(url, data, headers), timeout=120) as res:
            status, value = res.status, json.load(res)
    except urllib.error.HTTPError as err:
        status, value = err.code, json.load(err)
    assert status == expected, (status, value)
    return value


def wait(url):
    for _ in range(120):
        try:
            request(url)
            return
        except (OSError, urllib.error.HTTPError, AssertionError, ValueError):
            time.sleep(.25)
    raise AssertionError("fixture/runtime not healthy")


def fixture_url(container, port):
    line = docker("port", container, str(port)+"/tcp", quiet=True).strip()
    assert line.startswith("127.0.0.1:"), line
    return "http://" + line


def main():
    image = os.getenv("SKIFF_ATTACHMENT_RPC_IMAGE")
    if not image:
        image = "skiff-item149-attachment-rpc:local"
        docker("build", "-t", image, str(HERE.parent.parent/"runtime/bot-runtime"))
    prefix = "skiff-item149-rpc-" + secrets.token_hex(5)
    network, fixture, rpc = prefix, prefix+"-fixture", prefix+"-runtime"
    secret = secrets.token_hex(32)
    containers = []
    with tempfile.TemporaryDirectory(prefix=prefix+"-") as temporary:
        directory = Path(temporary)
        workspace = directory/"workspace"
        workspace.mkdir(mode=0o777)
        workspace.chmod(0o777)
        models = [{"id": "fixture/"+name, "name": name, "input": inputs, "context_window": 32000, "max_tokens": 4096}
                  for name, inputs in [("fixture-vision", ["text","image"]), ("fixture-text", ["text"])]]
        docker("network", "create", network, quiet=True)
        try:
            docker("run","-d","--name",fixture,"--network",network,"-p","127.0.0.1::19891",
                   "-v",str(HERE/"attachment-rpc-fixture.mjs")+":/tmp/fixture.mjs:ro",
                   "--entrypoint","node",image,"/tmp/fixture.mjs",quiet=True)
            containers.append(fixture)
            stats = fixture_url(fixture,19891)+"/stats"
            wait(stats)

            def start_runtime(name):
                docker("run","-d","--name",name,"--network",network,"-p","127.0.0.1::8090",
                       "--memory","768m","--cpus","2","--pids-limit","128",
                       "--read-only","--tmpfs","/tmp","--cap-drop","ALL","--security-opt","no-new-privileges",
                       "-v",str(workspace)+":/data/workspaces",
                       "-e","BOT_RUNTIME_SECRET="+secret,
                       "-e",f"SKIFF_CALLBACK_URL=http://{fixture}:19891",
                       image,quiet=True)
                containers.append(name)
                url=fixture_url(name,8090)
                wait(url+"/healthz")
                return url

            url=start_runtime(rpc)
            payload = {"fuel_base_url":f"http://{fixture}:19891/v1","fuel_token":"fixture-fuel-token",
                       "catalog":{"version":"fixture","default_model":"fixture/fixture-vision","data":models},"user_id":"a"*32,"bot_id":"b"*32,"session_key":"c"*64,"token":"d"*64,
                       "name":"Fixture","persona":"","memory":"","permission":"plain_chat","skills":[]}

            first_payload={**payload,"turn_id":"1"*32,"message":"ATTACHMENT_FIRST\n[File: note.txt]\n"+TEXT,"images":[IMAGE]}
            first=request(url+"/chat",first_payload,token=secret)
            assert first["text"]=="multimodal-first-ok",first
            print("PASS real Pi RPC received PNG image data URI and UTF-8 text attachment at upstream model", flush=True)

            second=request(url+"/chat",{**payload,"message":"ATTACHMENT_FOLLOWUP"},token=secret)
            assert second["text"]=="multimodal-followup-ok",second
            print("PASS same-session second turn sees original image and document text in model history", flush=True)

            docker("restart",rpc,quiet=True)
            url=fixture_url(rpc,8090)
            wait(url+"/healthz")
            assert request(url+"/chat",first_payload,token=secret)==first
            print("PASS stable turn ID returns prior result after process restart without calling the model twice", flush=True)
            restarted=request(url+"/chat",{**payload,"message":"ATTACHMENT_FOLLOWUP after process restart"},token=secret)
            assert restarted["text"]=="multimodal-followup-ok",restarted
            print("PASS persistent Pi JSONL restores image and document context after container restart", flush=True)

            retry_payload={**payload,"session_key":"1"*64,"turn_id":"2"*32,"message":"ATTACHMENT_RETRY","images":[IMAGE]}
            request(url+"/chat",retry_payload,expected=503,token=secret)
            retry=request(url+"/chat",retry_payload,token=secret)
            assert retry["text"]=="retry-once-ok",retry
            print("PASS failed image turn rolls back its Pi history and retries original input once",flush=True)

            oversized={**IMAGE,"data":base64.b64encode(bytes(128*1024)).decode()}
            quota=request(url+"/chat",{**payload,"user_id":"f"*32,"message":"quota test","images":[oversized]},expected=413,token=secret)
            assert quota["code"]=="CLOUD_STORAGE_QUOTA_EXCEEDED",quota
            print("PASS image input reservation participates in cloud storage quota admission",flush=True)

            if os.getenv("SKIFF_ATTACHMENT_RPC_STRESS") == "1":
                # Valid 2x2 PNG padded to exactly 20 MiB with a standard tEXt chunk.
                raw = base64.b64decode(PNG)
                chunk = b"tEXt" + b"comment\x00" + b"x"*((20*1024*1024)-len(raw)-12-8)
                large_raw = raw[:-12] + struct.pack("!I",len(chunk)-4) + chunk + struct.pack("!I",zlib.crc32(chunk)) + raw[-12:]
                assert len(large_raw)==20*1024*1024
                large={**IMAGE,"data":base64.b64encode(large_raw).decode()}
                result=request(url+"/chat",{**payload,"session_key":"9"*64,"message":"ATTACHMENT_LARGE","images":[large]*5},token=secret)
                assert result["text"]=="multimodal-large-ok",result
                print("PASS five full-size 20 MiB images delivered through bounded runtime",flush=True)

            text_url=start_runtime(prefix+"-text")
            unsupported=request(text_url+"/chat",{**payload,"model":"fixture/fixture-text","session_key":"e"*64,"message":"image","images":[IMAGE]},expected=503,token=secret)
            assert "does not support image attachments" in unsupported["error"],unsupported
            evidence=request(stats)
            assert evidence=={"firstRequests":1,"followupRequests":2,"textOnlyRequests":0,"quotaRefusals":1,"retryRequests":2},evidence
            print("PASS explicitly text-only model rejects images before provider call (no silent omission)",flush=True)
            print("PI ATTACHMENT RPC CHECKS PASSED",flush=True)
        finally:
            for container in reversed(containers):
                subprocess.run(["docker","rm","-f",container],stdout=subprocess.DEVNULL,check=False)
            subprocess.run(["docker","network","rm",network],stdout=subprocess.DEVNULL,check=False)


if __name__=="__main__":
    main()
