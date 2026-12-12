#!/usr/bin/env python3
"""Create a pre-authorized user using Identity account-center administrator access."""
import argparse
import base64
import getpass
import hashlib
import http.cookiejar
import json
import secrets
import urllib.error
import urllib.parse
import urllib.request

from public_config import public_origin

p = argparse.ArgumentParser(description=__doc__)
p.add_argument("--origin", help="Override SKIFF_PUBLIC_ORIGIN and skiff.local.json")
p.add_argument("--name", required=True)
p.add_argument("--email")
p.add_argument("--phone")
p.add_argument("--admin-identifier", help="Use administrator email/phone OTP instead of supplying a fresh account-center token")
a = p.parse_args()
if not a.email and not a.phone:
    p.error("provide --email and/or --phone")
origin = public_origin(a.origin)

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None

opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()), NoRedirect())
token = ""

def request(path, method="GET", body=None, form=False, expected=(200,)):
    headers = {"Accept": "application/json", "Origin": origin}
    if token:
        headers["Authorization"] = "Bearer " + token
    data = None
    if body is not None:
        headers["Content-Type"] = "application/x-www-form-urlencoded" if form else "application/json"
        data = (urllib.parse.urlencode(body) if form else json.dumps(body)).encode()
    try:
        response = opener.open(urllib.request.Request(origin+path, headers=headers, data=data, method=method), timeout=30)
    except urllib.error.HTTPError as ex:
        response = ex
    with response:
        status = response.status
        result = json.loads(response.read() or b"{}")
    if status not in expected:
        raise SystemExit(f"Identity {method} {path.split(chr(63),1)[0]} returned HTTP {status}")
    return status, result

if a.admin_identifier:
    verifier = secrets.token_urlsafe(64)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    state = secrets.token_urlsafe(32)
    redirect = origin + "/account/"
    params = {"client_id":"identity-account-frontend","response_type":"code","redirect_uri":redirect,
        "scope":"openid profile account:read account:write admin:read admin:write","state":state,
        "nonce":secrets.token_urlsafe(32),"code_challenge":challenge,"code_challenge_method":"S256"}
    _, authorization = request("/oauth2/authorize?" + urllib.parse.urlencode(params))
    login = {"identifier":a.admin_identifier,"login_challenge":authorization["login_challenge"]}
    request("/login/codes","POST",login)
    login["verification_code"] = getpass.getpass("Administrator verification code: ")
    _, result = request("/login","POST",login)
    response = result.get("response_parameters",{})
    if result.get("redirect_uri") != redirect or response.get("state") != state or not response.get("code"):
        raise SystemExit("Administrator authorization response failed validation")
    _, result = request("/oauth2/token","POST",{"grant_type":"authorization_code","client_id":"identity-account-frontend",
        "redirect_uri":redirect,"code":response["code"],"code_verifier":verifier},form=True)
    token = result["access_token"]
else:
    token = getpass.getpass("Fresh account-center administrator access token: ")

body = {"name":a.name, **({"email":a.email} if a.email else {}), **({"phone":a.phone} if a.phone else {})}
status, result = request("/admin/users","POST",body,expected=(201,409,428))
if status == 428:
    request("/api/reauth/verification-codes","POST",{})
    request("/api/reauth","POST",{"verification_code":getpass.getpass("Administrator reauthentication code: ")})
    status, result = request("/admin/users","POST",body,expected=(201,409))
if status == 409:
    raise SystemExit("User identifier already registered or in conflict")
print("User pre-registered; status",status)
