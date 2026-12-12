#!/usr/bin/env python3
"""Exercise the real local gateway, Identity login, Core proxy and Push device APIs."""
import argparse
import subprocess
import uuid
from login import API, Client, login
from register_user import admin_client, register

def main(credential_fixture=False):
    path = "/push/v1/admin/apps"
    Client().request(path, expected=401)
    admin = admin_client(redirect=API+"/skiff/operations/")
    apps = admin.request(path)["apps"]
    assert any(app["app_id"] == "skiff" and app["name"] == "派派协作 · PaiCo" for app in apps), "PaiCo app display name not provisioned"
    print("PASS: administrator 200; anonymous 401; preconfigured skiff")
    email = f"push-check-{uuid.uuid4().hex[:10]}@skiff.test"
    register(email)
    ordinary = login(email, client_id="identity-account-frontend",
                     redirect=API+"/account/", scope="openid profile account:read account:write", resource=None)
    ordinary.request(path, expected=403)
    print("PASS: ordinary account 403")
    # Write through the same operations Bearer flow, preserving the app name.
    app = next(app for app in apps if app["app_id"] == "skiff")
    admin.request(path+"/skiff", "PATCH", {"name":app["name"]})
    ordinary.request(path+"/skiff", "PATCH", {"name":app["name"]}, expected=403)
    print("PASS: administrator write / ordinary 403")
    if credential_fixture:
        # A local P-256 key, never used to contact Apple. Require a fresh
        # fixture app and leave the channel disabled.
        channel_path = path + "/skiff/channels"
        existing = admin.request(channel_path)["channels"]
        if any(ch["channel"] == "apns" and (ch["credentials_configured"] or ch["enabled"] or ch.get("public_config")) for ch in existing):
            raise AssertionError("credential fixture requires an unconfigured APNs channel")
        fixture_key = subprocess.check_output(["openssl","genpkey","-algorithm","EC",
                                              "-pkeyopt","ec_paramgen_curve:P-256"], text=True)
        data = {"enabled":False, "environment":"sandbox",
                "public_config":{"bundle_id":"com.example.skiff.fixture","team_id":"ABCDEFGHIJ","key_id":"KLMNOPQRST"},
                "credentials":{"private_key_p8":fixture_key}}
        channel = admin.request(channel_path+"/apns", "PUT", data)["channel"]
        assert channel["credentials_configured"] and not channel["enabled"]
        listed = admin.request(channel_path)["channels"]
        assert any(ch["channel"]=="apns" and ch["credentials_configured"] for ch in listed)
        assert "PRIVATE KEY" not in str(listed) and "credentials" not in channel
        print("PASS: APNs fixture key accepted through operations proxy, stored without plaintext response")
    subject = ordinary.request("/oauth2/userinfo")["sub"]
    user = login(email)
    internal = user.request("/api/me")["user_id"]
    device = "push-check-"+uuid.uuid4().hex
    register_path = "/push/v1/devices/register"
    payload = {"app_id":"skiff","device_id":device,"platform":"desktop","vendor":"other","channel":"web_local"}
    Client().request(register_path,"POST",payload,expected=401)
    result = user.request(register_path,"POST",payload)["device"]
    assert result["user_id"] == subject and subject != internal, "IDENTITY subject mismatch"
    user.request("/push/v1/devices/"+device+"/heartbeat?app_id=skiff","POST",{})
    user.request("/push/v1/devices/"+device+"?app_id=skiff","DELETE",expected=(200,204))
    print("PASS: device register, heartbeat and unregister via existing PaiCo token; Identity subject matches")

if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--credential-fixture", action="store_true", help="save a disabled synthetic APNs key in a fresh disposable stack only")
    main(parser.parse_args().credential_fixture)
