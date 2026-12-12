#!/usr/bin/env python3
"""Exercise real Pi RPC, actual extension callback authorization and cloud
Worker with only a deterministic, isolated model-transport fixture.
Run only against the dedicated local stack; never on production.
"""
import json
import os
import secrets
import subprocess
from model_fixture import managed_model
from login import HERE,login_registered as login
from verify import check,eventually

COMPOSE=["docker","compose","-p",os.getenv("SKIFF_COMPOSE_PROJECT","skiff-local"),"-f",str(HERE/"docker-compose.yml"),"--env-file",os.environ.get("SKIFF_LOCAL_ENV_FILE",str(HERE/".env"))]
def main():
    with managed_model(COMPOSE, "skiff-fixture", "skiff-test", 19891, (HERE / "pi-provider-fixture.mjs").read_text()):
        suffix=secrets.token_hex(5);owner=login("pi-owner-"+suffix+"@skiff.test");guest=login("pi-guest-"+suffix+"@skiff.test")
        base="/api/v1"
        def compose(*args):
            return subprocess.check_output(COMPOSE+list(args),text=True).strip()
        def mounts(service):
            cid=compose("ps","-q",service)
            return {m["Name"] for m in json.loads(subprocess.check_output(["docker","inspect",cid]))[0]["Mounts"] if m["Type"]=="volume"}
        core,chat,node,resource=map(mounts,["skiff-server","skiff-bot-runtime","skiff-cloud-node","skiff-resource"])
        bot_vol=next(v for v in core if v.endswith("_bot-workspaces"))
        worker_vol=next(v for v in node if v.endswith("_worker-workspaces"))
        assert bot_vol in chat and bot_vol not in node|resource and worker_vol not in core|chat|resource
        check("distinct Docker mounts on Core, Pai runtime, Worker and Resource")
        owner.request("/api/me")
        eventually(lambda: any(n["node_id"]=="cloud" and n["online"] for n in owner.request(base+"/nodes")), 30)
        visible=owner.request(base+"/projects","POST",{"name":"Visible project","description":"Verify scoped collaborator tools"},201)["id"]
        guest.request("/api/me")
        hidden=guest.request(base+"/projects","POST",{"name":"Other account project","description":"Cross-account isolation fixture"},201)["id"]
        bot=owner.request(base+"/bots","POST",{"name":"Pi fixture Pai","project_id":visible,"model":"skiff-fixture/skiff-test","worker_model":"skiff-fixture/skiff-test"},201)["id"];bp=base+"/bots/"+bot
        colleague=owner.request(base+"/bots","POST",{"name":"Fixture collaborator","project_id":visible},201)["id"]
        item=owner.request(base+"/items","POST",{"title":"Decision","project_id":visible},201)["id"]
        skill=owner.request(base+"/skills","POST",{"name":"Pi reference","content":"---\nname: pi-reference\ndescription: a deterministic test\n---\nRead this reference.\n"},201)
        owner.request(bp+"/skills","POST",{"skill_id":skill["skill_id"]},204)
        def tool(client,name,args=None,project=None):
            payload={"message":"SKIFF_TEST_TOOL "+json.dumps({"name":name,"args":args or {}})}
            if project:payload["project_id"]=project
            response=client.request(bp+"/tool-chat","POST",payload,200)
            assert "tool missing" not in response["text"],response
            return response["text"]
        listing=tool(owner,"projects",{"action":"list"})
        assert "HTTP 200" in listing and visible in listing and hidden not in listing,listing
        assert colleague in tool(owner,"pais",{"action":"list","query":"Fixture collaborator"})
        assert skill["skill_id"] in tool(owner,"skills",{"action":"list_mounted"})
        lookup=tool(owner,"devices",{"action":"list","project_id":visible,"online_only":True})
        assert "cloud" in lookup and "associated_with_project" in lookup and "command" not in lookup,lookup
        assert "cloud" in tool(owner,"devices",{"action":"list"})
        ordinary=owner.request(bp+"/chat","POST",{"message":"SKIFF_TEST_TOOL "+json.dumps({"name":"devices","args":{"action":"list","online_only":True}})},200)
        assert "HTTP 200" in ordinary["text"] and "cloud" in ordinary["text"],ordinary
        guest.request(bp+"/tool-chat","POST",{"message":"Not allowed"},403)
        check("real Pi RPC project, collaborator, Skill and read-only node lookup with user isolation")
        assert "HTTP 200" in tool(owner,"update_item",{"item_id":item,"status":"needs-you"})
        assert owner.request(base+"/items/"+item)["status"]=="needs-you"
        result=tool(owner,"device_tasks",{"action":"dispatch","project_id":visible,"task":"Draft a deterministic test note","node_id":"cloud","engine":"pi"})
        assert "HTTP 202" in result,result
        worker=json.loads(result.split("HTTP 202: ",1)[1])["worker_id"]
        def settled():
            w=owner.request(base+"/workers/"+worker)
            return w if w["status"] in ("succeeded","failed") else None
        w=eventually(settled,90)
        assert w["status"]=="succeeded" and "fixture worker completed" in w["log_summary"],w
        check("real Pi cloud Worker from Pai dispatch, persisted item and result")
        for client in [owner,guest]:
            user=client.request("/api/me")["user_id"]
            eventually(lambda: any(n["node_id"]=="cloud" and n["online"] for n in client.request(base+"/nodes")),30)
            member=client.request(base+"/bots","POST",{"name":"Worker isolation test"},201)["id"]
            catalog=client.request(base+"/chat-resources")
            assert any(a["engine"]=="pi" and a["available"] for a in catalog["agents"])
            prefs=client.request(base+"/bots/"+member+"/chat-defaults","PATCH",{"chat_engine":"builtin_pi","chat_model":"skiff-fixture/skiff-test"},409)
            assert prefs["code"]=="CHAT_DEFAULTS_PLATFORM_MANAGED"
            assert catalog["chat_defaults"]["effective_engine"]=="pi" and catalog["chat_defaults"]["effective_model"]=="skiff-fixture/skiff-test"
            work=client.request(base+"/bots/"+member+"/workers","POST",{"node_id":"cloud","task":"SKIFF_TEST_WORKER_WRITE"},202)["worker_id"]
            def done():
                row=client.request(base+"/workers/"+work)
                return row if row["status"] in ("failed","succeeded") else None
            row=eventually(done,90)
            assert row["status"]=="succeeded",row
            tenant="/data/worker-workspaces/"+user
            assert compose("exec","-T","skiff-cloud-node","cat",tenant+"/jobs/"+work+"/workspace/proof.txt")=="Worker proof from Pi",row
            def accurate():
                snapshot=client.request("/api/me")["cloud_storage"]
                measured=int(compose("exec","-T","skiff-cloud-node","node","-e","const fs=require('fs'),p=require('path');function size(d){return fs.readdirSync(d,{withFileTypes:true}).reduce((n,e)=>{const f=p.join(d,e.name);return n+(e.isDirectory()?size(f):e.isFile()?fs.statSync(f).size:0)},0)} console.log(size(process.argv[1]))",tenant))
                return measured>0 and measured==snapshot["worker_used_bytes"] and snapshot["bot_used_bytes"]>0 and snapshot["used_bytes"]==snapshot["bot_used_bytes"]+measured and snapshot["free_bytes"]==snapshot["quota_bytes"]-snapshot["used_bytes"]
            eventually(accurate,40)
            def sql(statement):
                return compose("exec","-T","postgres","psql","-At","-U","bootstrap","-d","skiff","-v","ON_ERROR_STOP=1","-c",statement)
            assert sql("SELECT count(*) FROM llm_usage_records WHERE user_id='"+user+"' AND source='pi'")!="0"
            sql("UPDATE users SET cloud_storage_quota_bytes=1 WHERE id='"+user+"'")
            try:
                denied=client.request(base+"/bots/"+member+"/workers","POST",{"node_id":"cloud","task":"over budget"},413)
                assert denied["code"]=="CLOUD_STORAGE_QUOTA_EXCEEDED",denied
            finally:
                sql("UPDATE users SET cloud_storage_quota_bytes=NULL WHERE id='"+user+"'")
            client.request(base+"/bots/"+member,"DELETE",expected=204)
            def cleaned():
                path=tenant+"/jobs/"+work
                return compose("exec","-T","skiff-cloud-node","node","-e","console.log(require('fs').existsSync(process.argv[1]))",path)=="false" and not sql("SELECT 1 FROM worker_workspace_cleanups WHERE worker_id='"+work+"'")
            eventually(cleaned,45)
        check("node acknowledged deletion and removed the completed job directory for each owner")
        check("two users run Pi file writes with separate identities, measured Worker bytes and shared quota enforcement")
        owner.request(base+"/projects/"+visible,"DELETE",expected=204)
        owner.request(bp+"/memory",expected=200)
        check("the independent Pai retains its memory after project deletion")
        print("PI RPC CHECKS PASSED (real runtime/extension, deterministic provider)",flush=True)
if __name__=="__main__": main()
