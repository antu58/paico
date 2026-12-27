import { expect, it } from "vitest";
import { effectiveConfig, supportedLevels, thinkingLabel, previewAgentProbes, probeCatalog } from "./agentModels";

it("retains device model and thinking capability selection", () => {
  const catalog = probeCatalog(previewAgentProbes.find(a=>a.engine==="agy"));
  expect(effectiveConfig({model:"agy/standard",thinking:"high"},catalog)).toMatchObject({model:"agy/standard",thinking:"high"});
  expect(effectiveConfig({model:"agy/fast",thinking:"high"},catalog)).toEqual({model:"agy/fast",thinking:"high",levels:["off"]});
});

it("shows future declared levels by ID and keeps withdrawn choices until reselected",()=>{
  const levels=["low","medium","high","xhigh","max","ultra","persistent","future_v2","future-v3"];
  const model={id:"one",supported_thinking_levels:[...levels,"future_v2","<level>","-flag","a".repeat(33),"a\\n"]};
  expect(supportedLevels(model)).toEqual(levels);
  expect(supportedLevels({id:"b",supported_thinking_levels:Array.from({length:33},(_,i)=>"x"+i)})).toHaveLength(32);
  expect(levels.slice(5).map(id=>thinkingLabel(id,"zh"))).toEqual(["超高","持续","future_v2","future-v3"]);
  expect(thinkingLabel("priority","en")).toBe("priority");
  expect(thinkingLabel("<level>","en")).not.toContain("<");
  expect(effectiveConfig({model:"one",thinking:"future-v3"},{data:[model]}).thinking).toBe("future-v3");
  expect(effectiveConfig({model:"one",thinking:"retired"},{data:[model]}).thinking).toBe("retired");
});
