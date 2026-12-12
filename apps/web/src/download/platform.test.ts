import { describe, expect, it } from "vitest";
import { detectDevice, visitorDevice } from "./platform";

describe("download recommendation", () => {
  it("distinguishes Apple Silicon and Intel by explicit hints and leaves an unknown Mac generic", () => {
    expect(detectDevice("Mozilla Macintosh Intel Mac OS X", "MacIntel", 0, { architecture: "arm" })).toEqual({ platform: "macos", target: "mac-arm" });
    expect(detectDevice("Mozilla Macintosh Intel Mac OS X", "MacIntel", 0, { architecture: "x86", bitness: "64" })).toEqual({ platform: "macos", target: "mac-x64" });
    expect(detectDevice("Mozilla Macintosh Intel Mac OS X", "MacIntel")).toEqual({ platform: "macos", target: undefined });
  });
  it("prioritizes iPad desktop UA, iPhone, Android and Windows correctly", () => {
    expect(detectDevice("Macintosh", "MacIntel", 5)).toEqual({ platform: "ipados", target: "ipados-stable" });
    expect(detectDevice("Mozilla iPhone CPU iPhone OS")).toEqual({ platform: "ios", target: "ios-stable" });
    expect(detectDevice("Linux Android 13", "Linux armv8")).toEqual({ platform: "android", target: "android" });
    expect(detectDevice("Windows NT 10.0; Win64; x64", "Win32")).toEqual({ platform: "windows", target: "win-x64" });
    expect(detectDevice("Windows NT 10.0", "Win32", 0, { architecture: "arm" })).toEqual({ platform: "windows", target: "win-arm" });
    expect(detectDevice("X11 Linux x86_64")).toEqual({ platform: "web" });
  });
  it("recovers when high-entropy hints are unavailable", async () => {
    const nav = { userAgent: "Android 14", platform: "Linux", maxTouchPoints: 5, userAgentData: {
      getHighEntropyValues: async () => { throw Error("not allowed"); },
    } } as unknown as Navigator;
    expect(await visitorDevice(nav)).toEqual({ platform: "android", target: "android" });
  });
});
