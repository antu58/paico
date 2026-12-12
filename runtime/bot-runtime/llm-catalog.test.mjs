import test from "node:test";
import assert from "node:assert/strict";
import {loadRuntimeCatalog} from "./llm-catalog.mjs";
import {fixtureFuel} from "./test-fixtures/fuel.mjs";

test("Pi selects the public model ID and keeps the per-turn token out of models.json", () => {
  const request = fixtureFuel("http://skiff-resource:8080");
  Object.assign(request.catalog.data[0], {baseUrl: "https://upstream.invalid", apiKey: "upstream-secret"});
  const config = loadRuntimeCatalog(request);
  assert.equal(config.select("missing"), "skiff/fixture/model");
  assert.equal(config.keys.SKIFF_LLM_TOKEN, request.fuel_token);
  const provider = JSON.parse(config.catalog).providers.skiff;
  assert.equal(provider.models[0].id, "fixture/model");
  assert.equal(provider.baseUrl, request.fuel_base_url);
  assert.equal(provider.apiKey, "$SKIFF_LLM_TOKEN");
  assert.doesNotMatch(config.catalog.toString(), /upstream|fixture-fuel-token/);
  assert.equal(loadRuntimeCatalog({...request,fuel_token:"next-fuel-token"}).keys.SKIFF_LLM_TOKEN, "next-fuel-token");
});
test("a missing grant or an empty catalog fails closed", () => {
  const request = fixtureFuel("http://skiff-resource:8080");
  assert.throws(() => loadRuntimeCatalog({...request, fuel_token:""}));
  assert.throws(() => loadRuntimeCatalog({...request, catalog:{...request.catalog,data:[]}}));
  assert.throws(() => loadRuntimeCatalog({file:"pi-models.json",environment:{OPENAI_API_KEY:"key"}}));
});
