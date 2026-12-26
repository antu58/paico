import { execFileSync } from "node:child_process";
import { hostname, platform, release, type } from "node:os";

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

export function localDeviceName(
  os = platform(),
  read = (key: string) => execFileSync("/usr/sbin/scutil", ["--get", key], {
    encoding: "utf8", timeout: 1000, stdio: ["ignore", "pipe", "ignore"],
  }),
): string {
  if (os !== "darwin") return hostname();
  for (const key of ["ComputerName", "LocalHostName"]) {
    try {
      const name = read(key).trim();
      if (name && !/^(?:bogon|localhost)(?:\.|$)/i.test(name)) return name;
    } catch { /* The setting may be absent. */ }
  }
  return "Mac";
}
