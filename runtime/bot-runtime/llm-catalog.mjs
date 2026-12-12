// Match the desktop Pi profile: the wire model ID is the public Skiff ID.
// The child resolves the short-lived token from its environment at startup.
export function loadRuntimeCatalog({fuel_base_url, fuel_token, catalog}) {
  const base = new URL(fuel_base_url);
  if (!["http:", "https:"].includes(base.protocol) || base.username || base.password ||
      base.search || base.hash || !base.pathname.endsWith("/v1") ||
      typeof fuel_token !== "string" || !fuel_token || /\s/.test(fuel_token) ||
      !catalog?.version || !Array.isArray(catalog.data)) throw new Error("Invalid fuel configuration");
  const models = catalog.data.map(m => ({
    id: m.id, name: m.name || m.id, contextWindow: m.context_window, maxTokens: m.max_tokens,
    reasoning: m.reasoning, input: m.input,
  }));
  if (!models.some(m => m.id === catalog.default_model)) throw new Error("No configured model");
  const provider = {
    api: "openai-completions", baseUrl: base.href, apiKey: "$SKIFF_LLM_TOKEN", authHeader: true,
    compat: {supportsStore: false, supportsDeveloperRole: false, maxTokensField: "max_tokens"}, models,
  };
  return {
    catalog: Buffer.from(JSON.stringify({providers: {skiff: provider}})),
    select: id => "skiff/" + (models.some(m => m.id === id) ? id : catalog.default_model),
    version: catalog.version, keys: {SKIFF_LLM_TOKEN: fuel_token},
  };
}
