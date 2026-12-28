import { readFileSync } from "node:fs";
import { connect } from "node:net";
import { join, resolve } from "node:path";
import { HttpProxyAgent } from "http-proxy-agent";
import { HttpsProxyAgent } from "https-proxy-agent";
import { SocksProxyAgent } from "socks-proxy-agent";

export type ServerSettings = {
  baseUrl: string;
  clientId: string;
  proxyMode: "system" | "direct" | "custom";
  proxyUrl: string;
};
export const defaultBaseUrl = "https://paico.example.com";
export const defaultBundleId = "com.paico.app";
export const defaultClientId = "skiff-client";
export const defaultProxyMode: ServerSettings["proxyMode"] = "system";
export const isLoopback = (host: string) =>
  ["localhost", "127.0.0.1", "::1", "[::1]"].includes(host.toLowerCase());
function parseProxyUrl(address: string): URL {
  const proxy = new URL(address);
  if (
    !["http:", "https:", "socks:", "socks4:", "socks5:", "socks5h:"].includes(
      proxy.protocol,
    ) ||
    !proxy.hostname ||
    /[;,=]/.test(proxy.host) ||
    proxy.username ||
    proxy.password ||
    proxy.search ||
    proxy.hash ||
    (proxy.pathname && proxy.pathname !== "/")
  )
    throw Error("请输入不含账号密码的 HTTP / SOCKS 代理地址");
  return proxy;
}
function proxyAddress(proxy: URL, protocol = proxy.protocol): string {
  return `${protocol}//${proxy.host}`;
}
// Chromium proxyRules accepts proxy server addresses, not full URLs. Node's
// SOCKS agent also accepts aliases that Chromium does not (socks and socks5h).
export function toElectronProxyRules(address: string): string {
  const proxy = parseProxyUrl(address);
  const protocol = ["socks:", "socks5h:"].includes(proxy.protocol)
    ? "socks5:"
    : proxy.protocol;
  return proxyAddress(proxy, protocol);
}
export function validateServerSettings(value: ServerSettings): ServerSettings {
  const url = new URL(value.baseUrl);
  if (
    url.protocol !== "https:" &&
    !(url.protocol === "http:" && isLoopback(url.hostname))
  )
    throw Error("服务器必须使用 HTTPS（本地开发可使用 HTTP loopback）");
  if (
    url.username ||
    url.password ||
    url.search ||
    url.hash ||
    url.pathname !== "/"
  )
    throw Error("服务器地址只能包含协议、主机和端口");
  if (!/^[A-Za-z0-9._:-]{1,128}$/.test(value.clientId))
    throw Error("OIDC Client ID 无效");
  if (!["system", "direct", "custom"].includes(value.proxyMode))
    throw Error("代理模式无效");
  const proxyUrl =
    value.proxyMode === "custom"
      ? proxyAddress(parseProxyUrl(value.proxyUrl))
      : "";
  return {
    baseUrl: url.origin,
    clientId: value.clientId,
    proxyMode: value.proxyMode,
    proxyUrl,
  };
}
function readConfig(file: string): Record<string, unknown> {
  let raw: string;
  try {
    raw = readFileSync(file, "utf8");
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return {};
    throw error;
  }
  let config;
  try {
    config = JSON.parse(raw);
  } catch {
    throw Error(`配置文件不是有效的 JSON：${file}`);
  }
  if (!config || typeof config !== "object" || Array.isArray(config))
    throw Error(`配置文件必须为 JSON 对象：${file}`);
  return config;
}

// Only these three non-secret values are embedded in the signed app. Never
// copy skiff.local.json or read the retired per-profile server-settings.json.
export function loadBuildConfig(
  packaged: boolean,
  env: NodeJS.ProcessEnv = process.env,
  directory = packaged ? process.resourcesPath : resolve(__dirname, "../../.."),
) {
  const config = directory
    ? readConfig(join(directory, packaged ? "skiff-build-config.json" : "skiff.local.json"))
    : {};
  function option(key: string, variable: string) {
    // Runtime environment variables cannot redirect an installed app.
    const override = !packaged && env[variable]?.trim();
    if (override) return override;
    const value = config[key];
    if (value == null) return "";
    if (typeof value !== "string") throw Error(`配置项 ${key} 必须为字符串`);
    return value.trim();
  }
  const baseUrl = option("gateway_origin", "SKIFF_GATEWAY_URL") || defaultBaseUrl;
  const clientId = option("oidc_client_id", "SKIFF_OIDC_CLIENT_ID") ||
    (baseUrl.startsWith("http://") ? "skiff-local-cli" : defaultClientId);
  const bundleId = option("apple_bundle_id", "SKIFF_APPLE_BUNDLE_ID") || defaultBundleId;
  if (!/^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+$/.test(bundleId))
    throw Error("Apple Bundle ID 无效");
  const settings = validateServerSettings({
    baseUrl, clientId, proxyMode: defaultProxyMode, proxyUrl: "",
  });
  return {
    gateway_origin: settings.baseUrl,
    oidc_client_id: settings.clientId,
    apple_bundle_id: bundleId,
  };
}

export function loadServerSettings(
  packaged: boolean,
  env: NodeJS.ProcessEnv = process.env,
  directory?: string,
): ServerSettings {
  const config = loadBuildConfig(packaged, env, directory);
  return {
    baseUrl: config.gateway_origin,
    clientId: config.oidc_client_id,
    proxyMode: defaultProxyMode,
    proxyUrl: "",
  };
}
export function parseSystemProxy(result: string): string[] {
  const protocols: Record<string, string> = {
    PROXY: "http:",
    HTTP: "http:",
    HTTPS: "https:",
    SOCKS: "socks5:",
    SOCKS4: "socks4:",
    SOCKS5: "socks5:",
  };
  const candidates: string[] = [];
  for (const item of result.split(";")) {
    const [kind, address] = item.trim().split(/\s+/);
    if (kind === "DIRECT") break;
    if (!protocols[kind] || !address) continue;
    try {
      const u = parseProxyUrl(protocols[kind] + "//" + address);
      candidates.push(proxyAddress(u));
    } catch {
      /* skip malformed entry */
    }
  }
  return candidates;
}
export async function proxyReachable(address: string): Promise<boolean> {
  const url = new URL(address),
    port = Number(
      url.port ||
        (url.protocol === "https:"
          ? 443
          : url.protocol === "http:"
            ? 80
            : 1080),
    );
  return new Promise((resolve) => {
    const sock = connect({ host: url.hostname.replace(/^\[|\]$/g, ""), port });
    const done = (result: boolean) => {
      sock.destroy();
      resolve(result);
    };
    sock.setTimeout(500);
    sock.once("connect", () => done(true));
    sock.once("error", () => done(false));
    sock.once("timeout", () => done(false));
  });
}
export async function resolveProxy(
  settings: ServerSettings,
  url: string,
  system: (url: string) => Promise<string>,
  reachable = proxyReachable,
): Promise<string | undefined> {
  if (settings.proxyMode === "direct" || isLoopback(new URL(url).hostname))
    return;
  try {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const result =
      settings.proxyMode === "custom"
        ? undefined
        : await Promise.race([
            system(url),
            new Promise<string>((resolve) => {
              timer = setTimeout(() => resolve("DIRECT"), 1000);
            }),
          ]).finally(() => clearTimeout(timer));
    const proxies =
      settings.proxyMode === "custom"
        ? [settings.proxyUrl]
        : parseSystemProxy(result || "DIRECT");
    for (const proxy of proxies)
      if (proxy && (await reachable(proxy))) return proxy;
  } catch {
    /* system proxy unavailable, go direct */
  }
}
export function requestAgent(target: URL, proxy?: string) {
  if (!proxy) return undefined;
  return proxy.startsWith("socks")
    ? new SocksProxyAgent(proxy)
    : target.protocol === "https:"
      ? new HttpsProxyAgent(proxy)
      : new HttpProxyAgent(proxy);
}
export function proxyEnvironment(
  proxy?: string,
  directHosts: string[] = [],
  inherited: NodeJS.ProcessEnv = {},
): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = {};
  const http = inherited.HTTP_PROXY || inherited.http_proxy;
  const https = inherited.HTTPS_PROXY || inherited.https_proxy;
  const all = inherited.ALL_PROXY || inherited.all_proxy;
  env.HTTP_PROXY = env.http_proxy = proxy || http || all || https || "";
  env.HTTPS_PROXY = env.https_proxy = proxy || https || all || http || "";
  env.ALL_PROXY = env.all_proxy = proxy || all || https || http || "";
  env.NO_PROXY = env.no_proxy = [
    ...new Set([
      "localhost",
      "127.0.0.1",
      "::1",
      ...directHosts.map((host) => host.replace(/^\[|\]$/g, "")),
      ...[inherited.NO_PROXY, inherited.no_proxy].join(",").split(/[,\s]+/).filter(Boolean),
    ]),
  ].join(",");
  return env;
}
