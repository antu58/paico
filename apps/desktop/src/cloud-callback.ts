import { createServer } from "node:http";

// Never let the renderer select a bind address or a generic HTTP handler.
function challenge(raw: string) {
  if (typeof raw !== "string" || raw.length > 8192 || !URL.canParse(raw)) return;
  const url = new URL(raw);
  const params = url.searchParams;
  const router = raw.startsWith("https://openrouter.ai/auth?");
  const key = router ? "callback_url" : "redirect_uri";
  const redirect = params.get(key);
  if (!redirect || params.getAll(key).length !== 1) return;
  const state = params.get("state");
  if (router) {
    // OpenRouter embeds its single-use nonce in the path instead of state.
    if (state !== null || !/^http:\/\/(?:127\.0\.0\.1|localhost):\d{4,5}\/oauth\/callback\/[\da-f-]{36}$/.test(redirect)) return;
  } else {
    if (!state || params.getAll("state").length !== 1) return;
    if (raw.startsWith("https://auth.openai.com/oauth/authorize?")) {
      if (redirect !== "http://localhost:1455/auth/callback") return;
    } else if (!raw.startsWith("https://claude.ai/oauth/authorize?") || !/^http:\/\/localhost:\d{4,5}\/callback$/.test(redirect)) return;
  }
  if (!URL.canParse(redirect)) return;
  const target = new URL(redirect);
  if (Number(target.port) >= 1024) return { target, state };
}

export class CloudCallback {
  private stop?: () => void;

  close() { this.stop?.(); }

  async wait(raw: string, expires: number) {
    this.close();
    const auth = challenge(raw);
    if (!auth || !Number.isFinite(expires) || expires <= Date.now()) return;
    const { target, state } = auth;
    return new Promise<string | undefined>(resolve => {
      const finish = (value?: string) => {
        if (this.stop !== cancel) return;
        this.stop = undefined;
        clearTimeout(timer);
        server.close();
        server.closeAllConnections();
        resolve(value);
      };
      const cancel = () => finish();
      const server = createServer({maxHeaderSize: 16384}, (req, res) => {
        const path = req.url || "";
        const value = target.origin + path;
        const params = URL.canParse(value) ? new URL(value).searchParams : undefined;
        const valid = req.method === "GET" && req.headers.host === target.host &&
          path.startsWith(target.pathname + "?") && value.length <= 8192 && !/[#\\]/.test(path) &&
          params?.getAll("code").length === 1 && !!params.get("code") &&
          params.getAll("state").length === (state ? 1 : 0) && params.get("state") === state &&
          !params.has("error") && Date.now() < expires;
        res.writeHead(valid ? 200 : 400, { "Content-Type":"text/plain; charset=utf-8",
          "Cache-Control":"no-store", "Referrer-Policy":"no-referrer", Connection:"close" });
        res.end(valid ? "请返回派派协作。 Return to PaiCo." : "Invalid callback");
        if (valid) finish(value);
      });
      this.stop = cancel;
      const timer = setTimeout(cancel, Math.min(expires - Date.now(), 300_000));
      server.maxConnections = 8;
      server.setTimeout(5000);
      server.on("error", cancel);
      server.listen(Number(target.port), "127.0.0.1");
    });
  }
}
