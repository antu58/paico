import { SettingsDialog } from "./SettingsDialog";
// Isolated renderer entry used only by HostSetup.audit.cjs.
import { createRoot } from "react-dom/client";
import "../styles.css";
import { DesktopHostSetup, HostGuide } from "./HostSetup";

const params = new URLSearchParams(location.search);
const theme = params.has("dark") ? "dark" : "light";
const lang = params.has("en") ? "en" : "zh";
document.documentElement.dataset.theme = theme;
document.documentElement.lang = lang;
const close = () => root.render(null);
const root = createRoot(document.getElementById("root")!);
const device = "Studio · 家庭工作站";
const scene = params.get("scene");
root.render(
  scene === "desktop" ? <DesktopHostSetup lang={lang} enabled close={close}
    user="synthetic" toggle={async () => true}
    node={{node_id:"test", name:device, agents:[], type:"device", online:true, owned:true, local:true,
      device_type:"desktop", supports_agents:true, supports_terminal:true, agent_probes:[
        {engine:"codex", managed:true, found:false, runnable:false, status:"not_installed"},
        {engine:"claude", managed:true, found:true, runnable:false, status:"needs_login"},
        ...(["pi-agent","cursor","opencode","copilot"] as const).map(engine=>({
          engine, managed:true, found:true, runnable:true, status:"ready" as const,
        })),
      ]}}/> :
  scene === "destination" ? <SettingsDialog lang={lang} language={lang} theme={theme} preview={false}
    setLanguage={close} setTheme={close} close={close}/> :
  <HostGuide close={close} lang={lang}/>
);
