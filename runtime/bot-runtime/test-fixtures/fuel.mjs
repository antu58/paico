export function fixtureFuel(origin, ids = ["fixture/model"]) {
  return {
    fuel_base_url: origin + "/v1", fuel_token: "fixture-fuel-token",
    catalog: {version: "fixture", default_model: ids[0], data: ids.map(id => ({
      id, name: id, context_window: 32000, max_tokens: 4096, input: ["text"],
    }))},
  };
}
