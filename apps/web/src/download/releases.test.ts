import { describe, expect, it, vi } from "vitest";
import { TARGETS, artifactUrl, loadChannels, parseManifest, parseRelease, releaseCheckPath, type Target } from "./releases";

const origin = "https://paico.example.test:8443";
const artifact = (arch = "universal", kind = "dmg") => ({
  filename: "PaiCo." + kind, kind, arch, size_bytes: 25_000_000,
  sha256: "a".repeat(64), sha512: "b".repeat(128),
  download_url: "/v1/public/apps/skiff/artifacts/example/download",
});
const envelope = (target: Target, artifacts: unknown[], external_url?: string) => ({
  latest: { version: "1.2.3", ...TARGETS[target], artifacts, external_url },
});

describe("public release manifest", () => {
  it("accepts only configured target IDs, schema 1 and HTTPS store channels", () => {
    expect(parseManifest({ schemaVersion: 2, overrides: { "ios-stable": { url: "https://apps.apple.com/app/id1" } } })).toEqual({});
    const parsed = parseManifest({ schemaVersion: 1, overrides: {
      "ios-stable": { url: "https://apps.apple.com/app/id123", version: "2.0" },
      "ios-beta": { url: "https://testflight.apple.com/join/abc" },
      "ipados-stable": { url: "https://unrelated.example/app" },
      "mac-arm": { url: "javascript:alert(1)" },
      "win-x64": { url: "https://user:secret@example.test/file.exe" },
      unknown: { url: "https://example.test/file.exe" },
    } });
    expect(Object.keys(parsed)).toEqual(["ios-stable", "ios-beta"]);
    expect(parsed["ios-stable"]).toMatchObject({ state: "available", version: "2.0", source: "manifest" });
  });
});

describe("release service adapter", () => {
  it("uses the complete required anonymous check parameters", () => {
    const url = new URL(releaseCheckPath("mac-arm"), origin);
    expect(url.pathname).toBe("/release/v1/public/apps/skiff/check");
    expect(Object.fromEntries(url.searchParams)).toEqual({ platform: "macos", arch: "arm64", channel: "stable", current_version: "0.0.0", current_build: "0" });
  });
  it("normalizes same-origin absolute and service-relative URLs only", () => {
    const suffix = "/release/v1/public/apps/skiff/artifacts/id/download";
    expect(artifactUrl(origin + suffix, origin)).toBe(origin + suffix);
    expect(artifactUrl(suffix, origin)).toBe(origin + suffix);
    expect(artifactUrl(suffix.slice(8), origin)).toBe(origin + suffix);
    for (const raw of ["javascript:alert(1)", "https://other.test" + suffix, "/api/secret", "//other.test" + suffix, suffix + "?redirect=/login"])
      expect(artifactUrl(raw, origin)).toBeUndefined();
  });
  it("distinguishes unpublished from malformed data", () => {
    expect(parseRelease({ latest: null }, "mac-arm", origin)).toEqual({ state: "unpublished" });
    expect(parseRelease({}, "mac-arm", origin)).toEqual({ state: "unavailable" });
    expect(parseRelease(envelope("win-arm", [artifact()]), "mac-arm", origin)).toEqual({ state: "unavailable" });
  });
  it("chooses a compatible installer with actual version, size and checksums", () => {
    const data = envelope("mac-arm", [artifact("x64"), artifact("arm64", "zip"), artifact("any")]);
    expect(parseRelease(data, "mac-arm", origin)).toMatchObject({
      state: "available", version: "1.2.3", filename: "PaiCo.dmg", sizeBytes: 25_000_000,
      sha256: "a".repeat(64), sha512: "b".repeat(128), source: "release",
      url: origin + "/release/v1/public/apps/skiff/artifacts/example/download",
    });
    expect(parseRelease(envelope("mac-arm", [artifact("x64")]), "mac-arm", origin)).toEqual({state:"unpublished"});
  });
  it("does not offer AAB bundles, bad hashes or unrelated downloads", () => {
    expect(parseRelease(envelope("android", [artifact("arm64", "aab"), { ...artifact("arm64", "apk"), sha256: "" }]), "android", origin)).toEqual({ state: "unpublished" });
    expect(parseRelease(envelope("android", [artifact("arm64", "apk")]), "android", origin)).toMatchObject({ state: "available" });
  });
  it("only offers Apple mobile distributions through actual App Store/TestFlight channels", () => {
    expect(parseRelease(envelope("ios-stable", [], "https://apps.apple.com/app/id123"), "ios-stable", origin)).toMatchObject({ state: "available" });
    expect(parseRelease(envelope("ipados-beta", [], "https://testflight.apple.com/join/abc"), "ipados-beta", origin)).toMatchObject({ state: "available" });
    expect(parseRelease(envelope("ios-stable", [], "https://testflight.apple.com/join/abc"), "ios-stable", origin)).toEqual({ state: "unpublished" });
  });
  it("checks each target without credentials, respects explicit per-target overrides, and isolates failures", async () => {
    const request = vi.fn<typeof fetch>(async (input, options) => {
      expect(options?.credentials).toBe("omit");
      expect(options?.cache).toBe("no-store");
      const url = new URL(String(input), origin);
      if (url.searchParams.get("platform") === "android") throw Error("offline");
      return Response.json({ latest: null });
    });
    const data = await loadChannels(origin, request, { schemaVersion: 1, overrides: { "ios-beta": { url: "https://testflight.apple.com/join/abc" } } });
    expect(request).toHaveBeenCalledTimes(Object.keys(TARGETS).length);
    expect(data.android.state).toBe("unavailable");
    expect(data["mac-arm"].state).toBe("unpublished");
    expect(data["ios-beta"]).toMatchObject({ state: "available", source: "manifest" });
  });
  it("times out stalled requests using AbortController rather than browser-specific timeout helpers", async () => {
    vi.useFakeTimers();
    try {
      const request = vi.fn<typeof fetch>((_input, options) => new Promise((_resolve, reject) => {
        options?.signal?.addEventListener("abort", () => reject(Error("timed out")), { once: true });
      }));
      const pending = loadChannels(origin, request);
      await vi.advanceTimersByTimeAsync(8000);
      expect(Object.values(await pending).every(channel => channel.state === "unavailable")).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });
});
