// Isolated renderer for Updates.audit.cjs. No session, gateway or device connection.
import { createRoot } from "react-dom/client";
import "../styles.css";
import { SettingsDialog } from "./SettingsDialog";
import { ToastProvider } from "./Toast";

import { useMessageSize } from "../preferences";

const english = location.search.includes("en");
const lang = english ? "en" : "zh";
document.documentElement.dataset.theme = english ? "dark" : "light";
document.documentElement.lang = lang;
function Settings() {
  return <ToastProvider lang={lang}>
  <SettingsDialog messageSize={useMessageSize()} lang={lang} preview={false} close={()=>{}} language={lang}
    setLanguage={()=>{}} theme="system" setTheme={()=>{}}/>
</ToastProvider>;
}
createRoot(document.getElementById("root")!).render(<Settings/>);
