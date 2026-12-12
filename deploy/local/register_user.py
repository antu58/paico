#!/usr/bin/env python3
"""Pre-register an email through the local Identity administrator API."""
import argparse
from login import API, MAIL, login, wait_code

ADMIN = "admin@skiff.test"
_admin = None

def admin_client(redirect=None):
    global _admin
    if _admin is None:
        _admin = login(ADMIN, client_id="identity-account-frontend",
            redirect=redirect or API+"/account/", scope="openid profile account:read account:write admin:read admin:write", resource=None)
    return _admin

def reauthenticate(client):
    prior = {x["ID"] for x in (client.request(MAIL+"/api/v1/messages")["messages"] or [])}
    client.request("/api/reauth/verification-codes","POST",{})
    client.request("/api/reauth","POST",{"verification_code":wait_code(client,ADMIN,prior)})

def register(email, name=None):
    client = admin_client()
    payload = {"email":email,"name":name or email.split("@",1)[0]}
    result = client.request("/admin/users","POST",payload,expected=(201,409,428))
    if result.get("error") == "reauthentication_required":
        reauthenticate(client)
        result = client.request("/admin/users","POST",payload,expected=(201,409))
    if result.get("error") == "identifier_already_used":
        return False
    if not result.get("id"):
        raise AssertionError("Identity did not create a user: "+str(result.get("error","unknown error")))
    return True

if __name__ == "__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("email")
    parser.add_argument("--name")
    args=parser.parse_args()
    print("User registered." if register(args.email,args.name) else "User already registered.")
