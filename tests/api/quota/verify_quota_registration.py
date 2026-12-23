#!/usr/bin/env python3
"""Check administrator-only registration against an isolated local stack."""
import secrets
import time
from login import API, MAIL, Client, begin_login, login
from register_user import register


def check_registration():
    email = "quota-unknown-"+secrets.token_hex(6)+"@skiff.test"
    client = Client()
    challenge, _, _ = begin_login(client)
    before = {msg["ID"] for msg in client.request(MAIL+"/api/v1/messages")["messages"] or []}
    payload = {"identifier":email,"login_challenge":challenge}
    client.request("/login/codes","POST",payload,headers={"Origin":API})
    time.sleep(1)
    for msg in client.request(MAIL+"/api/v1/messages")["messages"] or []:
        assert msg["ID"] in before or not any(x.get("Address","").lower()==email for x in msg.get("To",[])), "unknown account received a code"
    rejected=client.request("/login","POST",{**payload,"verification_code":"000000"},expected=(400,401,403),headers={"Origin":API})
    assert rejected.get("error") and "response_parameters" not in rejected
    assert register(email), "unknown login unexpectedly created a user"
    assert not register(email), "registration must be idempotent"
    # Use a second provisioned address for immediate login without waiting
    # on the first address's normal resend cooldown.
    registered="quota-owner-"+secrets.token_hex(6)+"@skiff.test"
    assert register(registered)
    owner=login(registered)
    assert owner.request("/api/me")["user_id"]
    print("PASS unknown email receives no code, cannot log in, is not created; administrator registers idempotently and registered user logs in",flush=True)
    return owner

if __name__=="__main__":
    check_registration()
