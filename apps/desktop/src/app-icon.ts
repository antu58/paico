import { join } from "node:path";
import type { TitleBarTheme } from "./window-chrome";

export const windowsAppId = "com.paico.app";

// Portable updates can leave an AppID-matched shortcut pointing to a retired EXE.
export function windowsAppDetails(exe: string, name: string) {
  return {
    appId: windowsAppId, appIconPath: exe, appIconIndex: 0,
    relaunchCommand: `"${exe}"`, relaunchDisplayName: name,
  };
}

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
