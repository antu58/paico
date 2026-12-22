import { SettingsDialog } from "./SettingsDialog";
// Isolated renderer entry used only by HostSetup.audit.cjs.
import { HostSync } from "../api/hostSync";
import { createRoot } from "react-dom/client";
import "../styles.css";
import { DesktopHostSetup, FirstPai, HostGuide } from "./HostSetup";
import { PaiMemoryDialog } from "./PaiHost";

const params = new URLSearchParams(location.search);
const theme = params.has("dark") ? "dark" : "light";
const lang = params.has("en") ? "en" : "zh";
document.documentElement.dataset.theme = theme;
document.documentElement.lang = lang;
const refresh = async () => { throw Error(); };
const close = () => root.render(null);
const root = createRoot(document.getElementById("root")!);
const device = "Studio · 家庭工作站";
const scene = params.get("scene");
const sync = new HostSync();
sync.watchLifecycle(new AbortController().signal);
sync.connection(true);
const bot = "b".repeat(32);
const batch = sync.begin();
batch.publish(batch.decode({host_schema_version:1,cursor:"synthetic",onboarding:{stage:"complete",
  setup_host_node_id:"desk",ever_configured:true,configured_host_node_ids:["desk"],ready_host_node_ids:["desk"],
  first_bot_id:bot,first_session_id:null,can_create_first:false},
  nodes:[{node_id:"desk",device_type:"desktop",host_protocol:1,host_attached:true,host_revision:"r1",owned:true,
    online:true,host_configured:true,host_ready:true,all_agents_disabled:false,capabilities:{memory_read:true}}],
  bots:[{id:bot,host_node_id:"desk",host_online:true,online:true,host_epoch:1,availability:"ready",
    chat:null,effective_chat:{engine:"codex",source:"host_default"}}]},false));
root.render(
  scene === "desktop" ? <DesktopHostSetup theme={theme} lang={lang} refresh={refresh}
    user="synthetic" toggle={async () => true} skip={params.has("skip") ? close : undefined}
    node={{node_id:"test", name:device, agents:[], type:"device", online:true, owned:true, local:true,
      device_type:"desktop", supports_agents:true, supports_terminal:true, agent_probes:[
        {engine:"codex", managed:true, found:false, runnable:false, status:"not_installed"},
        {engine:"claude", managed:true, found:true, runnable:false, status:"needs_login"},
      ]}}/> :
  scene === "destination" ? <SettingsDialog lang={lang} language={lang} theme={theme} preview={false}
    setLanguage={close} setTheme={close} close={close} uploadTarget={null} setUploadTarget={async()=>true}/> :
  scene === "name" ? <FirstPai theme={theme} lang={lang} scope="test" device={device} create={async () => { throw Error(); }}/> :
  scene === "memory" ? <PaiMemoryDialog lang={lang} device={device} lease={sync.memory(bot)} online={!params.has("offline")}
    close={close} read={async () => lang === "zh" ? "喜欢早上看简短的项目进展。" : "Prefers brief project updates in the morning."}/> :
  <HostGuide theme={theme} lang={lang} refresh={refresh} download={close}/>
);
