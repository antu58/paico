import type { MenuItemConstructorOptions } from "electron";
import { AppUpdater, downloadURL } from "./app-updater";
import { isChinese, localizedAppName } from "./branding";
import { isLoopback } from "./server-settings";

export function downloadPage(origin: string) {
  const url = new URL(origin);
  if (url.origin !== origin) throw Error("Invalid gateway");
  if (url.protocol === "http:" && isLoopback(url.hostname)) return origin + "/download";
  return downloadURL("/download", origin);
}

// No BrowserWindow parent: a hung renderer must never own the confirmation.
export class NativeUpdates {
  private active = false;
  private timer?: NodeJS.Timeout;
  private prompted?: string;
  private presented?: string;

  constructor(private updater: AppUpdater, private locale: () => string, private version: string,
    private ui: Pick<typeof import("electron"), "dialog" | "shell">) {}

  releaseTitle(label: string) {
    const zh = isChinese(this.locale());
    const beta = this.updater.available?.channel === "beta";
    return zh ? `发现${beta ? " Beta 版" : "正式版"} ${label}` : `${beta ? "Beta" : "Stable"} ${label} available`;
  }

  menuItem(): MenuItemConstructorOptions {
    const zh = isChinese(this.locale());
    const label = this.updater.available?.label;
    return {
      label: this.updater.busy ? (zh ? "正在更新…" : "Updating…")
        : this.updater.state.manual ? (zh ? `下载 ${label}…` : `Download ${label}…`)
        : label ? (zh ? `更新至 ${label}…` : `Update to ${label}…`)
        : zh ? "检查更新…" : "Check for Updates…",
      enabled: !this.updater.busy,
      click: () => void this.show(true),
    };
  }

  // Only a committed update card or notification badge acknowledges this release.
  rendererPresented(id?: string) {
    this.presented = id;
    this.sync();
  }

  sync() {
    clearTimeout(this.timer);
    const { status, required } = this.updater.state;
    const release = this.updater.available;
    if (this.active || this.updater.busy || status === "checking") return;
    if (!required && (!release || release.id === this.presented || status === "error")) return;
    if (this.prompted === this.key()) return;
    this.timer = setTimeout(() => void this.show(), required ? 0 : 5000);
  }

  private key() {
    const { required } = this.updater.state;
    return `${!!required}:${this.updater.available?.id ?? ""}`;
  }

  async show(check = false) {
    if (this.active || this.updater.busy) return;
    this.active = true;
    clearTimeout(this.timer);
    const { dialog, shell } = this.ui;
    try {
      for (;;) {
        const result = check ? await this.updater.check(true) : this.updater.available;
        const state = this.updater.state;
        if (this.updater.busy || state.status === "checking" ||
            (result === "current" ? state.status !== "current" : result !== this.updater.available)) return;
        this.prompted = this.key();
        const { required, origin, manual } = state;
        const locale = this.locale(), zh = isChinese(locale), title = localizedAppName(locale);
        const website = zh ? "前往官网下载" : "Download from Website";
        const retry = zh ? "重试" : "Retry";
        const reveal = zh ? "显示下载文件" : "Show Download";
        const ask = async (message: string, detail: string, buttons: string[], type: "info" | "warning" = "info") => {
          const presented = this.updater.state;
          const { response } = await dialog.showMessageBox({ title, type, message, detail, buttons, defaultId: 0, cancelId: buttons.length - 1 });
          if (this.updater.state !== presented) return -1;
          if (buttons[response] === website && origin) await shell.openExternal(downloadPage(origin));
          if (buttons[response] === reveal && this.updater.verifiedZip) shell.showItemInFolder(this.updater.verifiedZip);
          return response;
        };
        if (result === "current" && !required) {
          await ask(zh ? `${title} ${this.version} 已是最新版本` : `${title} ${this.version} is up to date`, "", [zh ? "好" : "OK"]);
          return;
        }
        let message = zh ? "无法检查更新" : "Could not check for updates";
        let detail = required ? (zh ? "当前版本过旧，请前往官网下载最新版本。" : "An update is required. Download the latest version from the website.")
          : zh ? "无法获取更新信息，请检查网络连接后重试。" : "Could not retrieve update information. Check your connection and try again.";
        const fallback = [retry, website];
        if (manual) {
          const hint = zh ? "请前往官网手动下载此版本。" : "This version requires a manual download from the website.";
          await ask(this.releaseTitle(manual.label), [manual.notes.slice(0, 240), hint].filter(Boolean).join("\n\n"),
            [website, zh ? "取消" : "Cancel"]);
          return;
        }
        if (result && result !== "current") {
          const buttons = [zh ? "立即更新" : "Update Now", website];
          if (!required) buttons.push(zh ? "稍后" : "Later");
          const notes = result.notes.slice(0, 240) || (zh ? "更新完成后将重新启动。" : "The app will restart after updating.");
          if (await ask(this.releaseTitle(result.label), notes, buttons) !== 0) return;
          await this.updater.install(result.id);
          const { error } = this.updater.state;
          if (!error) return;
          message = zh ? "更新失败" : "Update failed";
          detail = {
            check: zh ? "无法检查更新。" : "Could not check for updates.",
            download: zh ? "下载失败，请检查网络连接。" : "Download failed. Check your connection.",
            checksum: zh ? "更新包校验失败，请重新下载。" : "The download failed verification. Download it again.",
            identity: zh ? "更新包与当前应用不匹配。" : "This package does not match the installed app.",
            readonly: zh ? "当前位置不可写，请将应用移到可写目录。" : "Move the app to a writable folder.",
            development: zh ? "开发版本无法原位更新。" : "Development builds cannot be replaced in place.",
            install: zh ? "无法安装更新，请检查可用空间。" : "Could not install the update. Check available space.",
          }[error];
          if (error === "readonly" && this.updater.verifiedZip) fallback.push(reveal);
        }
        if (!required) fallback.push(zh ? "取消" : "Cancel");
        if (await ask(message, detail, fallback, "warning") !== 0) return;
        check = true;
      }
    } catch {
      dialog.showErrorBox(localizedAppName(this.locale()), isChinese(this.locale()) ? "无法完成更新操作，请重试。" : "Could not complete the update. Try again.");
    } finally {
      this.active = false;
      this.sync();
    }
  }
}
