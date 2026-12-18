// @vitest-environment jsdom
import { expect, it } from "vitest";
import { composerKey, composerPlatform } from "./composerKeys";

for (const platform of ["MacIntel","Win32","Linux x86_64"]) {
  it("preserves composition and keyboard navigation on " + platform, () => {
    const apple = composerPlatform({platform} as Navigator);
    const key = (init: KeyboardEventInit, busy = true, ready = true) =>
      composerKey(new KeyboardEvent("keydown",{key:"Enter",...init}),apple,busy,ready);
    expect(apple).toBe(platform==="MacIntel");
    expect(key({})).toBe("send");
    expect(key({},false)).toBe("send");
    expect(key({shiftKey:true})).toBeUndefined();
    expect(key({key:"Tab"})).toBe("queue");
    expect(key({key:"Tab"},false)).toBeUndefined();
    expect(key({key:"Tab"},true,false)).toBeUndefined();
    expect(key({key:"Tab",shiftKey:true})).toBeUndefined();
    expect(key({key:"Tab",isComposing:true})).toBeUndefined();
    expect(key({ctrlKey:true})).toBe(apple ? "newline" : "queue");
    expect(key({metaKey:true})).toBe(apple ? "queue" : undefined);
    expect(key({altKey:true})).toBe("queue");
    for (const modifier of [{altKey:true},{ctrlKey:true},{metaKey:true}]) {
      expect(key(modifier,false)).toBe(modifier.ctrlKey || apple && modifier.metaKey ? "newline" : undefined);
      expect(key({...modifier,isComposing:true})).toBeUndefined();
    }
  });
}
