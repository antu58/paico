#!/usr/bin/env python3
"""Exercise actual local Identity rotation; never print credentials."""
import secrets
from login import CLIENT, RESOURCE, Client, login_registered

email = "refresh-" + secrets.token_hex(5) + "@skiff.test"
client = login_registered(email)
assert client.token and client.refresh_token, "Identity must return both tokens"
original = client.request("/api/me")
old_access, old_refresh = client.token, client.refresh_token
for _ in range(2):
    result = Client().request("/oauth2/token", "POST", {"grant_type": "refresh_token", "client_id": CLIENT, "resource": RESOURCE, "refresh_token": client.refresh_token}, form=True)
    assert result["access_token"] != old_access and result["refresh_token"] != old_refresh
    client = Client(result["access_token"], result["refresh_token"])
    assert client.request("/api/me")["user_id"] == original["user_id"]
    old_access, old_refresh = client.token, client.refresh_token
print("PASS: real skiff-local OAuth2 authorization code + two refresh_token rotations; /api/me 200 for same user")
