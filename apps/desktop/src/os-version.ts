import { execFileSync } from "node:child_process";
import { platform, release, type } from "node:os";

export function localOSVersion(
  host = { platform: platform(), type: type(), release: release() },
  read = (flag: string) => execFileSync("/usr/bin/sw_vers", [flag], { encoding: "utf8", timeout: 2000 }).trim(),
): string {
  if (host.platform === "darwin") {
    try {
      const name = read("-productName").trim();
      const version = read("-productVersion").trim();
      if (name && version) return name + " " + version;
    } catch { /* fall back to the operating system kernel version */ }
  }
  return host.type + " " + host.release;
}
