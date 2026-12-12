import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { Agent, Node } from "../api/models";
import { AgentQuotaLine, DeviceRuntime, hardwareParts, quotaParts, resetLabel } from "./NodeTelemetry";

const gib = (n:number) => n * 1024 ** 3;
const node: Node = {node_id:"sample",name:"Desktop",type:"device",device_type:"desktop",online:true,agents:[],metrics:{cpu_percent:0,disk_used_bytes:gib(86),disk_total_bytes:gib(117)}};
const agent: Agent = {agent_id:"codex",kind:"codex",enabled:true};

describe("optional node telemetry",()=>{
  it("shows only valid values, including genuine zeroes",()=>{
    expect(hardwareParts(node,"zh").map(p=>p.text)).toEqual(["CPU 0%","硬盘 86/117 GB"]);
    const invalid={...node,metrics:{cpu_percent:-1,gpu_percent:Infinity,disk_used_bytes:500,disk_total_bytes:400}};
    expect(hardwareParts(invalid,"zh")).toEqual([]);
  });
  it("never renders hardware for iOS and Android, even if given metrics",()=>{
    for(const device_type of ["ios","android"] as const) expect(hardwareParts({...node,device_type},"zh")).toEqual([]);
  });
  it("omits cloud and offline hardware and shows actual desktop metrics",()=>{
    expect(hardwareParts({...node,type:"cloud",device_type:"cloud",metrics:{cpu_percent:85,gpu_percent:84}},"zh")).toEqual([]);
    expect(hardwareParts({...node,online:false},"zh")).toEqual([]);
    expect(hardwareParts({...node,metrics:{cpu_percent:85,gpu_percent:84,gpu_name:"NVIDIA",memory_used_bytes:gib(4),memory_total_bytes:gib(8),disk_used_bytes:gib(10),disk_total_bytes:gib(100)}},"zh").map(x=>x.text)).toEqual(["CPU 85%","内存 4/8 GB","GPU 84%","硬盘 10/100 GB"]);
  });
});

it("shows the real OS and status, even without telemetry",()=>{
  const html=renderToStaticMarkup(<DeviceRuntime node={{...node,online:false,os_version:"Ubuntu 24.04 LTS"}} lang="en"/>);
  expect(html).toContain("Ubuntu 24.04 LTS");expect(html).toContain("Device offline");expect(html).not.toContain("CPU");
  expect(renderToStaticMarkup(<DeviceRuntime node={{...node,device_type:"ios",os_version:"iOS 18.4"}} lang="zh"/>)).toContain("iOS 18.4");
});

describe("agent quota",()=>{
  const now=Date.parse("2026-12-07T00:00:00Z");
  it("hides the entire usage area when there are no valid windows",()=>{
    for(const quota of [undefined,{summary:"summary only"},{windows:[{name:"",used_percent:10},{name:"bad",used_percent:101},{group:"Hidden",name:"5h"}]}]){
      expect(renderToStaticMarkup(<AgentQuotaLine agent={{...agent,quota}} lang="zh"/>)).toBe("");
    }
    expect(quotaParts({...agent,enabled:false,quota:{windows:[{name:"7 days",used_percent:10}]}},"zh")).toEqual([]);
  });
  it("uses a single compact window label in both languages and the rounded remaining percentage",()=>{
    const a:Agent={...agent,quota:{scope:"shared",windows:[{name:"5小时窗口",used_percent:20.49},{name:"7-day window",used_percent:54},{name:"30分钟",used_percent:88},{name:"1 week",used_percent:100},{name:"24h",used_percent:0}]}};
    for(const lang of ["zh","en"] as const){
      expect(quotaParts(a,lang).map(({short,remaining})=>[short,remaining])).toEqual([["5h",80],["7d",46],["30m",12],["1w",0],["24h",100]]);
    }
    const html=renderToStaticMarkup(<AgentQuotaLine agent={a} lang="zh"/>);
    expect(html).toContain("共享额度");expect(html).toContain("width:46%");expect(html).toContain("quota-fill low");expect(html).toContain(">46%</span>");expect(html).not.toContain("已用");
    expect(html).not.toContain("quota-group-title");
  });
  it("formats future reset durations and omits invalid/past times without hiding real usage",()=>{
    const date=(minutes:number)=>new Date(now+minutes*60000).toISOString();
    expect(resetLabel(date(4*1440+17*60),"zh",now)).toBe("4天17小时后重置");
    expect(resetLabel(date(3*60+20),"en",now)).toBe("Resets in 3h 20m");
    expect(resetLabel(date(45),"zh",now)).toBe("45分钟后重置");
    expect(resetLabel("bad","en",now)).toBe("");
    const a:Agent={...agent,quota:{windows:[{name:"5-hour window",used_percent:20,resets_at:date(135)},{name:"7d",used_percent:54,resets_at:date(-1)}]}};
    expect(quotaParts(a,"zh",now)).toEqual([{group:"",short:"5h",remaining:80,reset:"2小时15分钟后重置",description:"5小时剩余 80% · 2小时15分钟后重置"},{group:"",short:"7d",remaining:46,reset:"",description:"7天剩余 46%"}]);
    expect(quotaParts(a,"en",now)[0].description).toBe("5-hour window: 80% remaining · Resets in 2h 15m");
  });
  it("groups valid windows in first-seen order for any agent and accepts old prefixed names",()=>{
    const a:Agent={...agent,kind:"custom",quota:{windows:[
      {group:"Invalid",name:"7d"},
      {group:" Gemini Models ",name:"7d",used_percent:11},
      {group:"Claude and GPT models",name:"7-day window",used_percent:0},
      {group:"",name:"Gemini Models · 5小时窗口",used_percent:4},
      {name:"30m",used_percent:10},
      {name:"Claude and GPT models · 5-hour window",used_percent:0},
      {group:"  ",name:"1w",used_percent:20},
    ]}};
    for (const lang of ["zh","en"] as const) {
      expect(quotaParts(a,lang,now).map(p=>[p.group,p.short])).toEqual([
        ["Gemini Models","7d"],["Claude and GPT models","7d"],["Gemini Models","5h"],["","30m"],["Claude and GPT models","5h"],["","1w"],
      ]);
      const html=renderToStaticMarkup(<AgentQuotaLine agent={a} lang={lang}/>);
      expect([...html.matchAll(/class="quota-group-title">([^<]+)/g)].map(m=>m[1])).toEqual(["Gemini Models","Claude and GPT models"]);
      expect([...html.matchAll(/class="quota-window-label">([^<]+)/g)].map(m=>m[1])).toEqual(["7d","5h","7d","5h","30m","1w"]);
      expect(html).not.toContain("Invalid");
    }
  });
  it("labels shared grouped quota once without changing the three-column windows",()=>{
    const windows=[{group:"Gemini Models",name:"7d",used_percent:11},{group:"Claude and GPT models",name:"5h",used_percent:4}];
    for(const lang of ["zh","en"] as const){
      const label=lang==="zh"?"共享额度":"Shared quota";
      const shared=renderToStaticMarkup(<AgentQuotaLine agent={{...agent,quota:{scope:"shared",windows}}} lang={lang}/>);
      expect(shared).toContain('aria-label="'+label+'"');
      expect(shared).toContain('class="quota-scope-label">'+label+'</span>');
      expect([...shared.matchAll(/class="quota-scope-label"/g)]).toHaveLength(1);
      expect([...shared.matchAll(/class="quota-percent">([^<]+)/g)].map(m=>m[1])).toEqual(["89%","96%"]);
      expect(renderToStaticMarkup(<AgentQuotaLine agent={{...agent,quota:{scope:"user",windows}}} lang={lang}/>)).not.toContain("quota-scope-label");
    }
  });
});
