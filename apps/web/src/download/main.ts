import "./download.css";
import { mountPreview } from "./preview-view";
import { loadChannels, formatSize, TARGETS, type Channel, type Channels, type Target } from "./releases";
import { detectDevice, visitorDevice, type Device } from "./platform";
import qrcode from "qrcode-generator";

const downloadIcon = '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 3v12m0 0-4.5-4.5M12 15l4.5-4.5M4 19h16"/></svg>';
const qrIcon = '<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><path d="M14 14h3v3h4v4h-7v-3"/></svg>';
const platformLabels = { macos: "macOS", windows: "Windows", android: "Android", ios: "iOS", ipados: "iPadOS", web: "" };
type Available = Extract<Channel, { state: "available" }>;
const dialog = document.getElementById("releaseDialog") as HTMLDialogElement;
const hero = document.getElementById("heroDlBtn") as HTMLAnchorElement;
let device = detectDevice(navigator.userAgent, navigator.platform, navigator.maxTouchPoints);
let releases: Channels | undefined;

function showQR(title: string, channel: Available) {
  document.getElementById("modalTitle")!.textContent = title;
  document.getElementById("modalDesc")!.textContent = [
    channel.version && "v" + channel.version, channel.filename, channel.sizeBytes && formatSize(channel.sizeBytes),
  ].filter(Boolean).join(" · ") || "用手机扫码打开安装通道";
  const box = document.getElementById("modalQr")!;
  try {
    const code = qrcode(0, "M");
    code.addData(channel.url);
    code.make();
    box.innerHTML = code.createSvgTag({ cellSize: 4, margin: 16, scalable: true });
    box.querySelector("svg")?.setAttribute("aria-label", "安装通道二维码");
    box.hidden = false;
  } catch {
    // An unusually long URL may not fit in a QR symbol. Keep the real link.
    box.hidden = true;
    box.replaceChildren();
  }
  document.getElementById("modalChecksum")!.textContent =
    channel.sha256 ? "SHA-256：" + channel.sha256 : "";
  const link = document.getElementById("modalDownload") as HTMLAnchorElement;
  link.href = channel.url;
  dialog.showModal();
}

document.getElementById("modalClose")!.onclick = () => dialog.close();
dialog.addEventListener("click", event => { if (event.target === dialog) {
  const bounds = dialog.getBoundingClientRect();
  if (event.clientX < bounds.left || event.clientX > bounds.right ||
      event.clientY < bounds.top || event.clientY > bounds.bottom) dialog.close();
} });

function iconLabel(icon: string, label: string) {
  const span = document.createElement("span");
  span.textContent = label;
  const template = document.createElement("template");
  template.innerHTML = icon;
  return [template.content, span] as const;
}

function setHero(current: Device, data?: Channels) {
  const group = current.platform === "ipados" ? "ios" : current.platform;
  for (const card of document.querySelectorAll<HTMLElement>(".dl-card")) {
    card.classList.toggle("featured", card.dataset.platform === group);
  }
  const target = current.target;
  const channel = target && data?.[target];
  const name = platformLabels[current.platform];
  let label = name ? "查看 " + name + " 客户端" : "查看全端下载";
  hero.href = "#download";
  if (channel?.state === "available" && target) {
    label = "下载 " + (target === "android" || target.endsWith("-stable") ? name : TARGETS[target].label);
    if (target.startsWith("mac-")) label = "下载 macOS " + TARGETS[target].label;
    hero.href = channel.url;
  }
  hero.replaceChildren(...iconLabel(downloadIcon, label));
}

const statusLabel = (channel: Channel, target: Target) => channel.state === "unavailable" ? "暂不可用" :
  target === "ios-beta" || target === "ipados-beta" ? "内测筹备中" : "暂未发布";

function row(target: Target, channel: Channel, label: string, primary: boolean, qr = true): HTMLElement {
  const wrap = document.createElement("div");
  wrap.className = "release-row";
  wrap.dataset.target = target;
  wrap.dataset.state = channel.state;
  const line = document.createElement("div");
  line.className = "release-line";
  const recommended = target === device.target;
  if (channel.state === "available") {
    const link = document.createElement("a");
    const platformMatch = device.target && TARGETS[device.target].platform === TARGETS[target].platform;
    link.className = "dl-btn" + (recommended || (primary && !platformMatch) ? " main" : "");
    link.href = channel.url;
    link.replaceChildren(...iconLabel(downloadIcon, label));
    line.append(link);
    if (qr) {
      const button = document.createElement("button");
      button.className = "dl-btn qr-action";
      button.type = "button";
      button.title = "扫码与发布信息";
      button.setAttribute("aria-label", label + "扫码与发布信息");
      button.innerHTML = qrIcon;
      button.onclick = () => showQR(label, channel);
      line.append(button);
    }
    const meta = document.createElement("span");
    meta.className = "release-meta";
    meta.textContent = [channel.version && "v" + channel.version, channel.sizeBytes && formatSize(channel.sizeBytes)].filter(Boolean).join(" · ");
    wrap.append(line);
    if (meta.textContent) wrap.append(meta);
  } else {
    const button = document.createElement("button");
    button.className = "dl-btn";
    button.type = "button";
    button.disabled = true;
    button.textContent = label + " · " + statusLabel(channel, target);
    line.append(button);
    wrap.append(line);
  }
  return wrap;
}

function card(platform: string): HTMLElement {
  return document.querySelector<HTMLElement>(`[data-platform="${platform}"] .dl-btns`)!;
}

function appleRows(data: Channels, channel: "stable" | "beta"): HTMLElement[] {
  const ios = ("ios-" + channel) as Target;
  const ipad = ("ipados-" + channel) as Target;
  const a = data[ios], b = data[ipad];
  const label = channel === "stable" ? "App Store" : "TestFlight";
  const same = a.state === b.state &&
    (a.state !== "available" || (b.state === "available" && a.url === b.url && a.version === b.version));
  if (same) return [row(device.platform === "ipados" ? ipad : ios, a, label, channel === "stable")];
  // If iPhone and iPad have separate releases, expose both (including their
  // individual unavailability); don't pretend one distribution covers both.
  const targets = device.platform === "ipados" ? [ipad, ios] : [ios, ipad];
  return targets.map(target => row(target, data[target], (target.startsWith("ipados") ? "iPadOS " : "iOS ") + label, channel === "stable"));
}

function renderReleases(data: Channels) {
  card("macos").replaceChildren(
    row("mac-arm", data["mac-arm"], "Apple Silicon", true),
    row("mac-x64", data["mac-x64"], "Intel 芯片", false),
  );
  card("windows").replaceChildren(
    row("win-x64", data["win-x64"], "x64 安装包", true),
    row("win-arm", data["win-arm"], "ARM64 版本", false),
  );
  card("ios").replaceChildren(...appleRows(data, "stable"), ...appleRows(data, "beta"));
  const android = data.android;
  const androidQr = document.createElement("button");
  androidQr.className = "dl-btn";
  androidQr.type = "button";
  androidQr.disabled = android.state !== "available";
  androidQr.replaceChildren(...iconLabel(qrIcon, "扫码下载 APK"));
  if (android.state === "available") androidQr.onclick = () => showQR("Android APK", android);
  card("android").replaceChildren(row("android", android, "APK 安装包", true, false), androidQr);
  setHero(device, data);
  document.documentElement.dataset.releases = "ready";
}

// No workbench bootstrap, login probe, auth state, storage or service worker.
mountPreview();
setHero(device);
void visitorDevice(navigator).then(result => {
  device = result;
  if (releases) renderReleases(releases);
  else setHero(device);
});
void loadChannels(location.origin).then(result => {
  releases = result;
  renderReleases(result);
});
