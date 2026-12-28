import { createRoot } from "react-dom/client";
import { basePath, isOperations } from "./routes";
import "./styles.css";
import { initializeDesktopAuth } from "./api/auth";
import { currentLanguage } from "./preferences";
document.title = currentLanguage() === "zh" ? "派派协作" : "PaiCo";
const root = createRoot(document.getElementById("root")!);
const operations = isOperations(location.pathname);
const login = location.pathname === "/login/";
if (!operations && !login && location.hash === "#account") sessionStorage.setItem("paico.openAccount", "1");
async function start() {
  if (login) {
    const { LoginPage } = await import("./components/WorkspaceDialogs");
    root.render(<LoginPage />);
    return;
  }
  if (operations) {
    const { IdentityPage } = await import("#identity-page");
    root.render(<IdentityPage />);
    return;
  }
  const [{default: App}] = await Promise.all([import("./App"), initializeDesktopAuth()]);
  root.render(<App />);
}
void start()
  .catch(() => {
    document.getElementById("root")!.textContent =
      currentLanguage() === "zh" ? "无法启动派派协作，请重启后重试。" : "Could not start PaiCo. Restart and try again.";
  });
if (
  !operations && !login && import.meta.env.PROD &&
  "serviceWorker" in navigator &&
  location.protocol !== "file:"
) {
  window.addEventListener(
    "load",
    () => {
      void navigator.serviceWorker
        .register(basePath + "sw.js")
        .catch(() => {
          /* PWA remains usable without offline cache */
        });
    },
    { once: true },
  );
}
