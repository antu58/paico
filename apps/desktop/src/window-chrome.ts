import type { BrowserWindowConstructorOptions, BrowserWindow } from "electron";
import { windowBackgroundColor } from "./branding";

export const TITLE_BAR_HEIGHT = 48;
export type TitleBarTheme = "light" | "dark";

export type WindowChrome = Readonly<{
  platform: NodeJS.Platform;
  immersive: boolean;
  titleBarHeight: number;
  controlsSide: "left" | "right" | "none";
  customWindowControls: boolean;
  insetLeft: number;
  insetRight: number;
}>;

export function getWindowChrome(platform: NodeJS.Platform): WindowChrome {
  const immersive = platform === "darwin" || platform === "win32";
  return {
    platform,
    immersive,
    titleBarHeight: immersive ? TITLE_BAR_HEIGHT : 42,
    controlsSide: platform === "darwin" ? "left" : platform === "win32" ? "right" : "none",
    customWindowControls: platform === "win32",
    insetLeft: platform === "darwin" ? 80 : 0,
    insetRight: 0,
  };
}

export function windowChromeOptions(
  platform: NodeJS.Platform,
  _theme: TitleBarTheme,
): Pick<BrowserWindowConstructorOptions, "titleBarStyle" | "trafficLightPosition"> {
  if (platform === "darwin") {
    // Center the 12px traffic lights on the renderer titlebar axis.
    return { titleBarStyle: "hiddenInset", trafficLightPosition: { x: 14, y: (TITLE_BAR_HEIGHT - 12) / 2 } };
  }
  if (platform === "win32")
    return { titleBarStyle: "hidden" };
  return {};
}

export function applyWindowChromeTheme(
  window: BrowserWindow | null,
  _platform: NodeJS.Platform,
  theme: TitleBarTheme,
) {
  if (!window || window.isDestroyed()) return;
  window.setBackgroundColor(windowBackgroundColor(theme === "dark"));
}
