#!/usr/bin/env python3
"""OIDC Authorization Code + PKCE via the actual local Gateway / Identity.

For the isolated local stack only: read the test email code from Mailpit.
No passwords, tokens or codes are printed.
"""
import argparse
import base64
import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import re
import secrets
import time
import urllib.error
import urllib.parse
import urllib.request

HERE = Path(__file__).resolve().parent
ENV = dict(line.split("=",1) for line in Path(os.environ.get("SKIFF_LOCAL_ENV_FILE",str(HERE/".env"))).read_text().splitlines() if line and not line.startswith("#") and "=" in line)
API = "http://127.0.0.1:"+ENV["SKIFF_PORT"]
MAIL = "http://127.0.0.1:"+ENV["SKIFF_MAIL_PORT"]
RESOURCE = API+"/api/skiff"
CLIENT = "skiff-local-cli"
REDIRECT = API+"/skiff/callback"

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None

class RequestFailure(AssertionError):
    def __init__(self, message, status, retry_after=0):
        super().__init__(message)
        self.status=status
        self.retry_after=retry_after

class Client:
    def __init__(self, token=None, refresh_token=None):
        self.token = token
        self.refresh_token = refresh_token
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()), NoRedirect())

    def request(self, path, method="GET", body=None, expected=200, form=False, headers=None):
        url = path if path.startswith("http") else API+path
        h = {"Accept":"application/json", **(headers or {})}
        if self.token and url.startswith(API+"/"):
            h["Authorization"] = "Bearer "+self.token
        if body is not None:
            if form:
                h["Content-Type"]="application/x-www-form-urlencoded"
                body=urllib.parse.urlencode(body).encode()
            else:
                h["Content-Type"]="application/json"
                body=json.dumps(body).encode()
        req=urllib.request.Request(url,body,h,method=method)
        try:
            response=self.opener.open(req,timeout=30)
        except urllib.error.HTTPError as err:
            response=err
        with response:
            raw=response.read()
            try: value=json.loads(raw)
            except (ValueError,UnicodeError): value=raw.decode(errors="replace")
            allowed=(expected,) if isinstance(expected,int) else expected
            if response.status not in allowed:
                # Avoid including token or verification code responses in an exception.
                detail= value.get("error","") if isinstance(value,dict) else ""
                cooldown=int(response.headers.get("Retry-After","0")) if detail=="verification code requested too soon" else 0
                raise RequestFailure(f"{method} {urllib.parse.urlsplit(url).path}: HTTP {response.status}, expected {allowed} ({detail})",response.status,cooldown)
            return value

def wait_code(client,identifier,prior):
    for _ in range(100):
        messages=client.request(MAIL+"/api/v1/messages")["messages"] or []
        for msg in messages:
            if msg["ID"] in prior: continue
            if not any(x.get("Address","").lower()==identifier.lower() for x in msg.get("To",[])): continue
            data=client.request(MAIL+"/api/v1/message/"+msg["ID"])
            text=data.get("Text","")+" "+data.get("HTML","")
            code=re.search(r"(?<![0-9])[0-9]{6}(?![0-9])",text)
            if code: return code.group()
        time.sleep(.2)
    raise AssertionError("local Identity did not send a verification code")

def begin_login(client, client_id=CLIENT, redirect=REDIRECT, scope="openid profile skiff.access", resource=RESOURCE):
    verifier=secrets.token_urlsafe(64)
    challenge=base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    state=secrets.token_urlsafe(24)
    params={"client_id":client_id,"response_type":"code","redirect_uri":redirect,"scope":scope,
        "state":state,"nonce":secrets.token_urlsafe(24),"code_challenge":challenge,"code_challenge_method":"S256"}
    if resource:
        params["resource"]=resource
    challenge_id=client.request("/oauth2/authorize?"+urllib.parse.urlencode(params))["login_challenge"]
    return challenge_id,verifier,state

def login(identifier, *, ensure_registered=False, client_id=CLIENT, redirect=REDIRECT, scope="openid profile skiff.access", resource=RESOURCE):
    if ensure_registered:
        from register_user import register
        register(identifier)
    client=Client()
    for attempt in range(3):
        challenge_id,verifier,state=begin_login(client,client_id,redirect,scope,resource)
        prior={x["ID"] for x in (client.request(MAIL+"/api/v1/messages")["messages"] or [])}
        payload={"identifier":identifier,"login_challenge":challenge_id}
        try:
            client.request("/login/codes","POST",payload,headers={"Origin":API})
            break
        except RequestFailure as error:
            if attempt==2 or not (error.status==429 and 0<error.retry_after<=120):
                raise
            # Respect the server's resend cooldown; request a fresh PKCE
            # challenge rather than replaying the rejected request.
            time.sleep(error.retry_after+1)
    payload["verification_code"]=wait_code(client,identifier,prior)
    result=client.request("/login","POST",payload,headers={"Origin":API})
    assert result["redirect_uri"]==redirect
    response=result["response_parameters"]
    assert response["state"]==state
    token_body={"grant_type":"authorization_code","code":response["code"],
        "redirect_uri":redirect,"client_id":client_id,"code_verifier":verifier}
    if resource:
        token_body["resource"]=resource
    token=client.request("/oauth2/token","POST",token_body,form=True)
    access=token["access_token"]
    return Client(access, token.get("refresh_token"))

def login_registered(identifier):
    return login(identifier,ensure_registered=True)

if __name__=="__main__":
    p=argparse.ArgumentParser()
    p.add_argument("email")
    p.add_argument("--output",required=True,help="new file to hold the local access token (0600)")
    p.add_argument("--ensure-registered",action="store_true",help="pre-register the local account using the bootstrap administrator")
    args=p.parse_args()
    client=login(args.email,ensure_registered=args.ensure_registered)
    me=client.request("/api/me")
    fd=os.open(args.output,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600)
    with os.fdopen(fd,"w") as f: f.write(client.token)
    print("Authenticated. User:",me["user_id"])
