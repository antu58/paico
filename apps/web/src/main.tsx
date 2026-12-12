import { createRoot } from "react-dom/client";
import App from "./App";
import "./styles.css";
import { initializeDesktopAuth } from "./api/auth";
import { currentLanguage } from "./preferences";
document.title = currentLanguage() === "zh" ? "派派协作" : "PaiCo";
void initializeDesktopAuth()
  .then(() => createRoot(document.getElementById("root")!).render(<App />))
  .catch(() => {
    document.getElementById("root")!.textContent =
      currentLanguage() === "zh" ? "无法启动派派协作，请重启后重试。" : "Could not start PaiCo. Restart and try again.";
  });
if (
  import.meta.env.PROD &&
  "serviceWorker" in navigator &&
  location.protocol !== "file:"
) {
  window.addEventListener(
    "load",
    () => {
      void navigator.serviceWorker
        .register(import.meta.env.BASE_URL + "sw.js")
        .catch(() => {
          /* PWA remains usable without offline cache */
        });
    },
    { once: true },
  );
}
