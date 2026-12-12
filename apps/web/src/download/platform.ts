import type { Platform, Target } from "./releases";

type Hints = { platform?: string; architecture?: string; bitness?: string };
export type Device = { platform: Platform; target?: Target };

export function detectDevice(ua: string, platform = "", touchPoints = 0, hints: Hints = {}): Device {
  const info = (ua + " " + platform + " " + (hints.platform ?? "")).toLowerCase();
  const architecture = hints.architecture?.toLowerCase() ?? "";
  const arm = /arm|aarch64/.test(architecture) || /\b(?:arm64|aarch64|armv8)\b/.test(info);
  const x64 = /x86|x64/.test(architecture) || /\b(?:x86_64|amd64|win64|x64)\b/.test(info);
  if (/ipad/.test(info)) return { platform: "ipados", target: "ipados-stable" };
  if (/iphone|ipod|\bios\b/.test(info)) return { platform: "ios", target: "ios-stable" };
  if (/android/.test(info)) return { platform: "android", target: "android" };
  if (/mac/.test(info) && touchPoints > 1) return { platform: "ipados", target: "ipados-stable" };
  if (/windows|win32/.test(info)) return { platform: "windows", target: arm ? "win-arm" : "win-x64" };
  // Apple Silicon Safari commonly reports "Intel Mac"; only explicit CPU
  // hints distinguish the chip. An unknown Mac receives both choices.
  if (/mac/.test(info)) return { platform: "macos", target: arm ? "mac-arm" : x64 ? "mac-x64" : undefined };
  return { platform: "web" };
}

export async function visitorDevice(nav: Navigator): Promise<Device> {
  const uaData = (nav as Navigator & { userAgentData?: Hints & {
    getHighEntropyValues?: (keys: string[]) => Promise<Hints>;
  } }).userAgentData;
  let hints: Hints = uaData ?? {};
  try {
    if (uaData?.getHighEntropyValues) {
      hints = { ...hints, ...await uaData.getHighEntropyValues(["architecture", "bitness", "platform"]) };
    }
  } catch { /* Browser may decline the optional hint. */ }
  return detectDevice(nav.userAgent, nav.platform, nav.maxTouchPoints, hints);
}
