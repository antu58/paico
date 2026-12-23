import test from "node:test";
import assert from "node:assert/strict";
import { redactedTextProjection } from "./chat-stream.mjs";
import { conversationScope, preserveOwnerProjectPaths } from "./bot-context.mjs";
import { redactor } from "./cloud-agents.mjs";

test("stream redaction holds split credentials and replaces sanitized prefixes",()=>{
  const literals=["private token value","fixture-login-private","/private/host/path"];
  const frames=[],projection=redactedTextProjection(frame=>frames.push(frame),redactor(literals,[]),()=>literals);
  projection.update("你好");
  assert.deepEqual(frames,[{type:"delta",delta:"你好"}]);
  for(const text of ["你好 private ","你好 private token ","你好 private token value ","你好 private token value fixture-login-","你好 private token value fixture-login-private ","你好 private token value fixture-login-private https://user:password@","你好 private token value fixture-login-private https://user:password@host 后续"]){projection.update(text)}
  projection.update("你好 private token value fixture-login-private https://user:password@host 后续",true);
  const serialized=JSON.stringify(frames);
  for(const secret of ["private token","fixture-login-","user:password"])assert.ok(!serialized.includes(secret),secret);
  const final=frames.reduce((text,frame)=>frame.type==="snapshot"?frame.text:text+frame.delta,"");
  assert.equal(final,"你好 [redacted] [redacted] https://[redacted]@host 后续");
});

function replay(input,size,{secrets=[],paths=[],scope,check=()=>{}}={}){
  const clean=redactor(secrets,paths);
  let visible="",frames=0,seed=565;
  const projection=redactedTextProjection(frame=>{
    visible=frame.type==="snapshot"?frame.text:visible+frame.delta;
    frames++;
    check(visible,frame);
  },text=>clean(text,{preserveProjectPaths:scope&&preserveOwnerProjectPaths(conversationScope(scope))}).trim(),()=>[...secrets,...paths]);
  for(let i=0;i<input.length;){
    seed=(Math.imul(seed,1664525)+1013904223)>>>0;
    i+=size||1+seed%3;
    projection.update(input.slice(0,i));
  }
  const partial={visible,frames};
  projection.update(input,true);
  return {partial,visible};
}

test("Item #565: mixed Markdown advances monotonically without a whitespace or EOF flush",()=>{
  for(const input of [
    "你好世界","**你好**，我来帮你。","好的，我来检查MacBook上的工作目录。","Hello world.",
    "### 状态\n- **加粗**和`代码`，用`code`核对PaiCo的iOS端API与GitHub状态。\n* 第二项正常。",
    "使用v1.2.task-list和GitHub检查。",
    "查看[文档](https://github.com/antu58/paico/blob/main/runtime/bot-runtime/chat-stream.mjs)。",
    "编号fixture-325d3e08-1afb-46fe-9ebd-5c3fe5648791。"
  ])for(const size of [1,3,0]){
    const {partial,visible}=replay(input,size,{check:(text,frame)=>{
      assert.equal(frame.type,"delta",input);
      assert.ok(frame.delta&&input.startsWith(text));
    }});
    assert.equal(partial.visible,input);
    assert.ok(partial.frames>=2);
    if(size===1&&input.startsWith("**"))assert.equal(partial.frames,input.length);
    assert.equal(visible,input);
  }
});

test("every intermediate display hides even a partial credential (1, 3 and seeded random chunks)",()=>{
  const body="aB9cDe0FgHi2JkLmN3pQrStUvWxYz";
  const cases=[
    ...["sk-","ghp_","gho_","github_pat_","id_pat_","xoxb-","AIza","ya29."].map(prefix=>[prefix+body]),
    ["AKIA"+"B12C34D56E78F90G"],
    ["eyJhYmNkZWZnaA.YXNkZmdoaWpr.aabbccddeeff"],
    ["sk-acct.example."+body],
    [body],[body.slice(0,12)+"+/"+body.slice(12)+"=="],
    ["Bearer fake.payload+fragment==","Bearer "],["Authorization: Basic YWJjZGVmZ2g=","Authorization: Basic "],
    ["-----BEGIN RSA PRIVATE KEY-----\n"+body+"\n-----END RSA PRIVATE KEY-----"],
    ["https://u.ser:p%40ss@host:8443/a","","https://[redacted]@host:8443/a"],
    ["socks5://测试:私'密@proxy","","socks5://[redacted]@proxy"],
    ["_https://demo:fixture@host_","","_https://[redacted]@host_"],
    ["password=rot'ated","password="],
    ["token=abc.123","token="],["secret=隐私值","secret="],["password='two words'","password="],
    ['api_key = "quoted \\"hidden\\" text"',"api_key = "],["access_token=`跨片 管理`","access_token="],
    ["token='multi\nline'","token="],["密码：假样例","密码："],["token=\"unfinished value","token=","[redacted]",{},true],
    ["内测**示例**私密 值","","[redacted]",{secrets:["内测**示例**私密 值"]}],
    ["fixture-\0private-code","","[redacted]",{secrets:["fixture-private-code"]}],
    ["受管\0值","","[redacted]",{secrets:["受管\0值"]}],
    ["/private/provider/home/login","","[redacted-path]",{paths:["/private/provider/home"]}]
  ];
  for(const [value,label="",replacement="[redacted]",options={},unfinished=false] of cases){
    const prefix="回复：",suffix=unfinished?"":" 后续。",expected=prefix+replacement+suffix;
    for(const size of [1,3,0])for(const ending of new Set([suffix,""])){
      const {visible}=replay(prefix+value+ending,size,{...options,check:text=>{
        // An assignment label may be public until the value causes a
        // replacement; not even the first character of its value may be.
        assert.ok(expected.startsWith(text)||(prefix+label).startsWith(text),value+" -> "+text);
      }});
      assert.equal(visible,prefix+replacement+ending,value);
    }
  }
});

test("an empty pending word cannot clear text; real replacements and refreshed literals still snapshot",()=>{
  const secrets=[],frames=[];
  const projection=redactedTextProjection(frame=>frames.push(frame),text=>redactor(secrets)(text),()=>secrets);
  projection.update("之前的回答。");
  projection.update("");
  projection.update("MacBook");
  assert.deepEqual(frames,[{type:"delta",delta:"之前的回答。"}]);
  projection.update("MacBook状态。");
  assert.deepEqual(frames.at(-1),{type:"snapshot",text:"MacBook状态。"});
  secrets.push("MacBook");
  projection.update("MacBook状态。",true);
  assert.deepEqual(frames.at(-1),{type:"snapshot",text:"[redacted]状态。"});
});

test("chunked Chinese prose survives generic and private path masking",()=>{
  for(const size of [1,3,0]){
    const {visible}=replay("`skiff`/轻舟、Macbook：/src/main.go修改后，检查 /work/dist。运行目录 /internal/pai/cli",size,{paths:["/internal/pai"]});
    assert.equal(visible,"`skiff`/轻舟、Macbook：[redacted-path]修改后，检查 [redacted-path]。运行目录 [redacted-path]");
  }
});

test("forwarded owner origin grants no path access in live or final text",()=>{
  const owner={permission:"plain_chat",root_origin:"owner_workbench",workspace_write_mode:"direct",memory_audience:"owner_workbench"};
  for(const size of [1,3,0])for(const [extra,visible] of [[{},true],[{workspace_write_mode:"continuation"},true],
    [{workspace_write_mode:"none",memory_audience:"external"},false],[{workspace_write_mode:undefined},false],
    [{memory_audience:undefined},false],[{memory_audience:"external"},false],[{memory_mode:"read_only"},false],[{project_id:"bound"},false]]){
    const input="路径/etc/passwd，路径为/root/.ssh/id_rsa。/Users/张三/My Work/repo检查；C:\\Users\\张三\\repo，/中文目录/abc。/private/pai/bin执行。";
    const expected=visible?input.replace("/private/pai/bin","[redacted-path]"):"路径[redacted-path]，路径为[redacted-path]。[redacted-path]检查；[redacted-path]，[redacted-path]。[redacted-path]执行。";
    const result=replay(input,size,{paths:["/private/pai"],scope:{...owner,...extra},check:text=>assert.ok(expected.startsWith(text),text)});
    assert.equal(result.visible,expected);
    assert.equal(result.partial.visible,expected);
  }
});

test("Markdown, Unicode filenames, spaced segments and consecutive paths stay safe in every frame",()=>{
  for(const [path,expected,kept=path.includes("/sandbox/runtime/")?expected:path] of [
    ["**/etc/passwd**、**/root/.ssh/id_rsa**","**[redacted-path]**、**[redacted-path]**"],
    ["__/etc/passwd__","__[redacted-path]__"],
    ["/Users/张三/abc工资表.xlsx","[redacted-path]"],
    ["/Users/abc机密/财务.xlsx核对完成","[redacted-path]核对完成"],
    ["/sandbox/runtime/temp机密/二/样本.txt","[redacted-path]"],
    ["/sandbox/runtime/abc机密文件.txt","[redacted-path]"],
    ["/sandbox/runtime/sub (copy)/work/list.txt","[redacted-path]"],
    ["C:\\Users\\张三\\My Documents\\Private File.xlsx","[redacted-path]"],
    ["/work/src后检查/etc/passwd","[redacted-path]后检查[redacted-path]"],
    ["/sandbox/runtime/app/[team]/page.tsx","[redacted-path]"],
    ["/sandbox/runtime/pages/[id]/finance/report.xlsx","[redacted-path]"],
    ["/sandbox/runtime/reports/复核表[1].xlsx","[redacted-path]"],
    ["看[说明](/sandbox/runtime/app/[team]/page.tsx)继续","看[说明]([redacted-path])继续"],
    ["[/sandbox/runtime/pages/[id]/finance/report.xlsx](docs.md)","[[redacted-path]](docs.md)"],
    ["进入/sandbox/runtime/app/[team]后继续","进入[redacted-path]后继续"],
    ["请查/sandbox/runtime/reports/复核表[1].xlsx核对完成","请查[redacted-path]核对完成"],
    ["/sandbox/runtime/config.json-backup","[redacted-path]"],
    ["/sandbox/runtime/archived/2026-12-18.bak-财务","[redacted-path]"],
    ["/root/.ssh/id_rsa.pub-new","[redacted-path]"],
    ["/work/app后端/资料.txt","[redacted-path]"],
    ["/work/app后端/secret/report.txt","[redacted-path]"],
    ["/work/src后检查/sandbox/runtime/config.json-backup","[redacted-path]后检查[redacted-path]","/work/src后检查[redacted-path]"],
    ["项目为 /work/src 如有问题见 docs.md。","项目为 [redacted-path] 如有问题见 docs.md。"]
  ])for(const size of [1,3,0]){
    const owner={permission:"plain_chat",root_origin:"owner_workbench",workspace_write_mode:"direct",memory_audience:"owner_workbench"};
    for(const scope of [undefined,owner]){
      const want=(scope?kept:expected)+"，复核。";
      const {visible,partial}=replay(path+"，复核。",size,{scope,paths:["/sandbox/runtime"],check:text=>assert.ok(want.startsWith(text),text)});
      assert.equal(partial.visible,want);
      assert.equal(visible,want);
    }
  }
});
