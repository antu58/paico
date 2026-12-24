import { join } from "node:path";
import type { TitleBarTheme } from "./window-chrome";

export function appIconPath(assets: string, theme: TitleBarTheme, platform = process.platform) {
  if (platform === "darwin") return join(assets, `icon-${theme}.png`);
  if (platform === "win32") return join(assets, `icon-${theme}.ico`);
  return join(assets, `icon-linux-${theme}.png`);
}

export function trayIconPath(assets: string, theme: TitleBarTheme, platform = process.platform) {
  if (platform === "win32") return join(assets, "tray-color.ico");
  return platform === "darwin" ? join(assets, "trayTemplate.png") : appIconPath(assets, theme, platform);
}

export class AppIconManager {
  constructor(
    private apply: (theme: TitleBarTheme) => void,
    private theme: TitleBarTheme = "light",
  ) {
    this.apply(this.theme);
  }

  getTheme(): TitleBarTheme { return this.theme; }

  setSystemTheme(theme: TitleBarTheme) {
    if (theme === this.theme) return;
    this.apply(theme);
    this.theme = theme;
  }
}
