// Apply persisted appearance preferences before the application renders (also works
// under Electron's script-src 'self' policy). The favicon follows the OS independently.
(() => {
  let theme = "system";
  try {
    const storedTheme = localStorage.getItem("skiff.theme");
    if (["system", "light", "dark"].includes(storedTheme)) theme = storedTheme;
  } catch { /* storage may be unavailable during startup */ }
  document.documentElement.dataset.theme = theme;
  const light = theme === "light" ||
    (theme === "system" && matchMedia("(prefers-color-scheme: light)").matches);
  document.querySelector('meta[name="theme-color"]')
    ?.setAttribute("content", light ? "#ffffff" : "#08090a");
})();
