import type { MenuItemConstructorOptions } from "electron";
import { existsSync } from "node:fs";
import { join, resolve } from "node:path";

// Preserve application settings independently of the visible app name.
export function desktopProfile(appData: string, override?: string) {
  const legacyName = "@skiff/desktop";
  const legacy = join(appData, legacyName);
  const skiff = join(appData, "Skiff");
  const hasSettings = (path: string) =>
    ["server-settings.json", "desktop-settings.json", "runner-settings.json", "auth-session.enc"]
      .some((file) => existsSync(join(path, file)));
  const path = override
    ? resolve(override)
    : hasSettings(legacy) || (!hasSettings(skiff) && (existsSync(legacy) || !existsSync(skiff)))
      ? legacy
      : skiff;
  return { path, storageName: path === skiff ? "Skiff" : legacyName };
}

const isChinese = (locale: string) => /^zh(?:[-_]|$)/i.test(locale);

export function localizedAppName(locale: string) {
  return isChinese(locale) ? "派派协作" : "PaiCo";
}

export function trayLabels(locale: string) {
  return isChinese(locale) ? {
    open: "打开派派协作", check: "检查更新", quit: "退出派派协作",
    powerError: "无法更新防休眠设置",
  } : {
    open: "Open PaiCo", check: "Check for Updates", quit: "Quit PaiCo",
    powerError: "Could not update sleep prevention",
  };
}

export function trayMenuTemplate(locale: string, power: MenuItemConstructorOptions, open: () => void, check: () => void, quit: () => void): MenuItemConstructorOptions[] {
  const labels = trayLabels(locale);
  return [
    { label: labels.open, click: open },
    power,
    { label: labels.check, click: check },
    { type: "separator" },
    { label: labels.quit, click: quit },
  ];
}

// Electron's built-in menu roles keep their native shortcuts but use English
// labels by default even on a Chinese system. Translate just their labels.
const chineseMenuLabels: Record<string, string> = {
  filemenu: "文件", editmenu: "编辑", viewmenu: "显示", windowmenu: "窗口",
  help: "帮助", services: "服务", hideothers: "隐藏其他", unhide: "全部显示",
  close: "关闭窗口", undo: "撤销", redo: "重做", cut: "剪切", copy: "复制",
  paste: "粘贴", pasteandmatchstyle: "粘贴并匹配样式", delete: "删除", selectall: "全选",
  showsubstitutions: "显示替换", togglesmartquotes: "智能引号", togglesmartdashes: "智能破折号",
  toggletextreplacement: "文本替换", startspeaking: "开始朗读", stopspeaking: "停止朗读",
  reload: "重新加载", forcereload: "强制重新加载", toggledevtools: "开发者工具",
  resetzoom: "实际大小", zoomin: "放大", zoomout: "缩小", togglefullscreen: "切换全屏",
  minimize: "最小化", zoom: "缩放", front: "全部置于前台",
  substitutions: "替换", speech: "朗读",
};
export function nativeMenuLabel(locale: string, role: string | undefined, fallback: string) {
  const zh = isChinese(locale);
  const key = (role || fallback).toLowerCase();
  if (key === "about") return zh ? "关于派派协作" : "About PaiCo";
  if (key === "hide") return zh ? "隐藏派派协作" : "Hide PaiCo";
  if (key === "quit") return zh ? "退出派派协作" : "Quit PaiCo";
  return zh ? chineseMenuLabels[key] || fallback : fallback;
}

// Use the shared Web canvas tokens during startup and native window resizing.
export function windowBackgroundColor(dark: boolean) {
  return dark ? "#08090a" : "#ffffff";
}

export function credentialStorage(
  profile: ReturnType<typeof desktopProfile>,
  platform: NodeJS.Platform,
  packaged: boolean,
  signing: unknown,
) {
  // Keep the previous behavior on other operating systems.
  if (platform !== "darwin") return {
    storageName: profile.storageName,
    sessionData: profile.path,
    authFile: join(profile.path, "auth-session.enc"),
    ssoPartition: "persist:skiff-sso",
    useMockKeychain: false,
  };
  const fingerprint = signing && typeof signing === "object" &&
    "certificate" in signing && typeof signing.certificate === "string" &&
    /^[a-f0-9]{40}$/i.test(signing.certificate)
      ? signing.certificate.toLowerCase()
      : null;
  if (packaged && fingerprint) return {
    // Never ask the OS to open the old Electron/development keychain item.
    // Same signing certificate => same namespace across languages/rebuilds.
    storageName: "Skiff Desktop " + fingerprint,
    sessionData: join(profile.path, "signed-sessions", fingerprint),
    authFile: join(profile.path, "auth-session-" + fingerprint + ".enc"),
    ssoPartition: "persist:skiff-sso",
    useMockKeychain: false,
  };
  // The mock keychain is solely for Chromium's temporary profile; the app
  // must never persist login credentials with mock or ad-hoc encryption.
  return {
    storageName: "Skiff Desktop Temporary",
    sessionData: null,
    authFile: null,
    ssoPartition: "skiff-sso",
    useMockKeychain: true,
  };
}
