#!/usr/bin/env python3
"""Verify authenticated managed model discovery and an optional short real SSE call.

Run on the isolated local stack only. Never prints tokens, keys or model text.
"""
import argparse
import json
import re
import secrets
import subprocess
import urllib.request

from login import API, Client, login_registered

MODELS = "/api/v1/llm/v1/models"
CHAT = "/api/v1/llm/v1/chat/completions"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--probe-upstream", action="store_true", help="one short, paid model call (max_tokens=8)")
    args = parser.parse_args()
    Client().request(MODELS, expected=401)
    Client().request(CHAT, "POST", {}, expected=401)
    owner = login_registered("llm-proxy-" + secrets.token_hex(4) + "@skiff.test")
    me = owner.request("/api/me")
    user = me["user_id"]
    assert re.fullmatch(r"[a-f0-9]{32}", user)
    assert me["llm_usage"]["enabled"] and "daily_token_limit" not in me["llm_usage"] and "monthly_token_limit" not in me["llm_usage"]
    catalog = owner.request(MODELS)
    assert catalog["object"] == "list" and len(catalog["data"]) == 4
    assert catalog["default_model"] == "bailian/qwen3.8-flash"
    allowed = {"id", "object", "owned_by", "created", "name", "context_window", "max_tokens", "reasoning", "input", "is_default", "supported_thinking_levels", "default_thinking"}
    assert all(set(m) <= allowed for m in catalog["data"])
    assert {m["id"] for m in catalog["data"]} == {"bailian/qwen3.8-flash", "bailian/qwen4-max", "bailian/deepseek-v4.1-flash", "bailian/glm-5.4"}
    print("PASS: 2 unauthenticated 401; authenticated 4 managed models, configured default, zero credential fields; unlimited policy")
    owner.request(CHAT, "POST", {"model": "invalid-managed-model", "messages": []}, expected=400)
    if not args.probe_upstream:
        return
    node = "llm-probe-" + secrets.token_hex(4)
    owner.request("/api/v1/nodes/register-device", "POST", {"node_id": node, "name": "LLM verification", "device_type": "desktop", "supports_agents": True})
    request = urllib.request.Request(API + CHAT, json.dumps({"messages": [{"role": "user", "content": "Reply OK only."}], "max_tokens": 8, "stream": True}).encode(), {
        "Authorization": "Bearer " + owner.token, "Accept": "text/event-stream", "Content-Type": "application/json", "X-Skiff-Node-Id": node,
    })
    usage = None
    done = False
    try:
        with owner.opener.open(request, timeout=60) as response:
            assert response.status == 200 and response.headers.get("Content-Type", "").startswith("text/event-stream")
            for raw in response:
                if not raw.startswith(b"data:"):
                    continue
                event = raw[5:].strip()
                if event == b"[DONE]":
                    done = True
                    continue
                payload = json.loads(event)
                assert "error" not in payload, "Upstream stream failed"
                if payload.get("usage"):
                    usage = payload["usage"]
        assert done and usage is not None, "Upstream did not include final usage"
        total = usage["total_tokens"]
        assert isinstance(total, int) and total > 0
        # The local DB is the authoritative accounting source. IDs are validated
        # above or assembled from hex; no credential is inserted in this query.
        sql = f"SELECT source,prompt_tokens,completion_tokens,total_tokens,status FROM llm_usage_records WHERE user_id='{user}' AND node_id='{node}' ORDER BY created_at DESC LIMIT 1"
        record = subprocess.check_output(["docker", "exec", "skiff-local-postgres-1", "psql", "-U", "bootstrap", "-d", "skiff", "-Atc", sql], text=True).strip().split("|")
        assert record == ["pi", str(usage["prompt_tokens"]), str(usage["completion_tokens"]), str(total), "succeeded"], "accounting differs from SSE usage"
        summary = owner.request("/api/me")["llm_usage"]
        assert summary["today_tokens"] == total and summary["month_tokens"] == total
        print(f"PASS: 1 short real SSE inference, prompt={usage['prompt_tokens']}, completion={usage['completion_tokens']}, total={total}; node attribution, DB and /api/me agree")
    finally:
        owner.request("/api/v1/nodes/" + node, "DELETE", expected=204)


if __name__ == "__main__":
    main()
