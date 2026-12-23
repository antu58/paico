// Isolated renderer for Updates.audit.cjs. No session, gateway or device connection.
import { createRoot } from "react-dom/client";
import "../styles.css";
import { SettingsDialog } from "./SettingsDialog";
import { ToastProvider } from "./Toast";

const english = location.search.includes("en");
const lang = english ? "en" : "zh";
document.documentElement.dataset.theme = english ? "dark" : "light";
document.documentElement.lang = lang;
createRoot(document.getElementById("root")!).render(<ToastProvider lang={lang}>
  <SettingsDialog lang={lang} preview={false} close={()=>{}} language={lang}
    setLanguage={()=>{}} theme="system" setTheme={()=>{}}/>
</ToastProvider>);
