import { expect, it } from "vitest";
import { effectiveConfig, previewAgentProbes, probeCatalog } from "./agentModels";

it("retains device model and thinking capability selection", () => {
  const catalog = probeCatalog(previewAgentProbes.find(a=>a.engine==="agy"));
  expect(effectiveConfig({model:"agy/standard",thinking:"high"},catalog)).toMatchObject({model:"agy/standard",thinking:"high"});
  expect(effectiveConfig({model:"agy/fast",thinking:"high"},catalog)).toEqual({model:"agy/fast",thinking:"off",levels:["off"]});
});
