import { describe, expect, it } from "vitest";
import { HERO_BOTS, initialPreview, threadStatus, updatePreview } from "./preview";

describe("isolated workbench preview", () => {
  it("expands Pai rows independently and selects a thread without changing others", () => {
    const expanded = updatePreview(initialPreview, { type: "toggle", id: "dev" });
    expect(expanded.opened).toEqual(["ella", "dev"]);
    expect(updatePreview(expanded, { type: "toggle", id: "ella" }).opened).toEqual(["dev"]);
    const selected = updatePreview(initialPreview, { type: "select", id: "t4" });
    expect(selected.selectedTid).toBe("t4");
    expect(selected.opened).toEqual(["ella", "dev"]);
    expect(initialPreview.opened).toEqual(["ella"]);
  });
  it("reflects an approved or declined card exactly once across the preview", () => {
    const thread = HERO_BOTS[0].threads[1];
    const approved = updatePreview(initialPreview, { type: "approve" });
    expect(threadStatus(approved, thread)).toBe("run");
    expect(updatePreview(approved, { type: "decline" })).toBe(approved);
    const declined = updatePreview(initialPreview, { type: "decline" });
    expect(threadStatus(declined, thread)).toBe("read");
    expect(updatePreview(declined, { type: "approve" })).toBe(declined);
    expect(threadStatus(initialPreview, thread)).toBe("att");
    expect(threadStatus(approved, HERO_BOTS[0].threads[2])).toBe("done");
  });
});
