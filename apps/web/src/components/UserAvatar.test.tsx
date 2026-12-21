// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { sha256 } from "@noble/hashes/sha256";
import { bytesToHex } from "@noble/hashes/utils";
import App from "../App";
import { AccountCenter } from "./AccountCenter";
import { clearUserAvatarCache, UserAvatarError } from "../api/userAvatar";
import type { SkiffApi, UserProfile, Workspace } from "../api/models";
import type { WorkspaceEvent } from "../api/notifications";
import { previewSeed } from "../api/seed";
import { previewMcp } from "../api/previewMcp";
import { previewSecrets } from "../api/secrets";
import { previewDeviceTools } from "../api/deviceTools";
import { createPreviewCloud } from "../api/previewCloud";

const harness = vi.hoisted(() => ({
  apiOverride: undefined as SkiffApi | undefined,
  storageMap: new Map<string, string>(),
}));

const previewStorage = vi.hoisted(() => ({
  getItem: (key: string) => harness.storageMap.get(key) ?? null,
  setItem: (key: string, value: string) => { harness.storageMap.set(key, value); },
  removeItem: (key: string) => { harness.storageMap.delete(key); },
  clear: () => harness.storageMap.clear(),
}));

vi.mock("../api", async () => {
  const { createPreviewApi } = await import("../api/preview");
  const preview = createPreviewApi(previewStorage);
  return {
    get api() { return harness.apiOverride ?? preview; },
    nodeApi: { subscribe: () => () => {}, clear: () => {}, resyncActive: async () => {}, activeFor: () => [], rememberReceived: () => {} },
  };
});

function makePngBytes(tag: number): Uint8Array {
  return new Uint8Array([
    0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
    0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
    tag & 0xff, (tag >> 8) & 0xff, 0x11, 0x22, 0x33, 0x44,
  ]);
}

let host: HTMLDivElement;
let root: Root;
let urlSeq = 0;
let revokedUrls: string[] = [];
const origCreateObjectURL = URL.createObjectURL;
const origRevokeObjectURL = URL.revokeObjectURL;

beforeEach(async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("localStorage", previewStorage);
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
  Element.prototype.scrollIntoView = () => {};
  HTMLElement.prototype.scrollTo = vi.fn();
  window.matchMedia = vi.fn().mockImplementation(query => ({
    matches: false,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  }));
  urlSeq = 0;
  revokedUrls = [];
  URL.createObjectURL = vi.fn(() => `blob:test-avatar-${++urlSeq}`);
  URL.revokeObjectURL = vi.fn((url: string) => { revokedUrls.push(url); });
  harness.apiOverride = undefined;
  harness.storageMap.clear();
  await clearUserAvatarCache();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  if (root) await act(async () => root.unmount());
  host?.remove();
  harness.apiOverride = undefined;
  await clearUserAvatarCache();
  URL.createObjectURL = origCreateObjectURL;
  URL.revokeObjectURL = origRevokeObjectURL;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const flush = () => act(async () => {
  await new Promise(resolve => setTimeout(resolve, 20));
});

function selectFile(input: HTMLInputElement, file: File) {
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  input.dispatchEvent(new Event("change", { bubbles: true }));
}

describe("AccountCenter user avatar editor", () => {
  it("supports upload, loading state, validation errors, and bilingual reset", async () => {
    const account = { user_id: "usr-1", name: "Alice", email: "alice@example.com" };
    let resolveUpload!: () => void;
    const onUpload = vi.fn(
      (file: File) =>
        new Promise<void>((resolve, reject) => {
          if (file.type === "text/plain") {
            reject(new UserAvatarError("invalid_type"));
            return;
          }
          resolveUpload = resolve;
        }),
    );
    const onDelete = vi.fn(async () => {});

    const renderDialog = async (
      lang: "zh" | "en",
      profile: UserProfile | null,
      avatarUrl: string | null,
    ) => {
      await act(async () => {
        root.render(
          <AccountCenter
            lang={lang}
            preview={true}
            close={() => {}}
            deleted={async () => {}}
            account={account}
            userProfile={profile}
            avatarUrl={avatarUrl}
            onUploadAvatar={onUpload}
            onDeleteAvatar={onDelete}
          />,
        );
      });
    };

    // Default state: shows initial, no reset button
    await renderDialog("en", { user_id: "usr-1", avatar_url: null, avatar_sha256: null, avatar_updated_at: null }, null);
    const dialog = document.querySelector("dialog[open]")!;
    expect(dialog.querySelector(".account-name-row")?.textContent).toContain("Alice");
    expect(dialog.querySelector(".user-avatar-reset")).toBeNull();
    expect(dialog.querySelector(".account-name-row img")).toBeNull();

    // Validation error on unsupported file
    const fileInput = dialog.querySelector<HTMLInputElement>("input.user-avatar-file-input")!;
    await act(async () => {
      selectFile(fileInput, new File(["bad"], "bad.txt", { type: "text/plain" }));
    });
    expect(dialog.querySelector('[role="alert"]')?.textContent).toContain("Only PNG, JPEG, and WebP");

    // Start upload -> shows uploading state
    const pngFile = new File([makePngBytes(1)], "avatar.png", { type: "image/png" });
    await act(async () => {
      selectFile(fileInput, pngFile);
    });
    expect(dialog.querySelector(".user-avatar-trigger")?.getAttribute("aria-label")).toBe("Uploading…");
    await act(async () => { resolveUpload(); });

    // Uploaded state (zh): displays blob image and Reset button
    const sha = bytesToHex(sha256(makePngBytes(1)));
    await renderDialog(
      "zh",
      { user_id: "usr-1", avatar_url: `/api/v1/users/usr-1/avatar/${sha}`, avatar_sha256: sha, avatar_updated_at: "2026-12-10T10:00:00Z" },
      "blob:test-avatar-custom",
    );
    const img = dialog.querySelector<HTMLImageElement>(".account-name-row img")!;
    expect(img).toBeTruthy();
    expect(img.src).toBe("blob:test-avatar-custom");
    await act(async () => dialog.querySelector<HTMLButtonElement>(".user-avatar-trigger")!.click());
    const resetBtn = dialog.querySelector<HTMLButtonElement>(".user-avatar-reset")!;
    expect(resetBtn.textContent).toBe("恢复默认头像");
    await act(async () => resetBtn.click());
    expect(onDelete).toHaveBeenCalledTimes(1);
  });
});

describe("App end-to-end user avatar synchronization", () => {
  it("syncs custom avatar across rail, settings, account menu, and chat in Preview mode without raw /api/v1/users URLs", async () => {
    localStorage.setItem("skiff.language", "zh");
    await act(async () => { root.render(<App />); });
    await flush();

    // Open account popover -> Settings
    const railButton = host.querySelector<HTMLButtonElement>(".account-button")!;
    expect(railButton.querySelector("img")).toBeNull();
    await act(async () => railButton.click());
    const settingsBtn = [...document.querySelectorAll<HTMLButtonElement>(".account-options button")]
      .find(btn => btn.textContent?.includes("设置"))!;
    await act(async () => settingsBtn.click());
    await flush();

    const settings = document.querySelector<HTMLDialogElement>("dialog.settings-dialog[open]")!;
    expect(settings.querySelector("input.user-avatar-file-input")).toBeNull();
    await act(async () => settings.querySelector<HTMLButtonElement>(".profile-identity")!.click());
    const dialog = document.querySelector<HTMLDialogElement>("dialog.profile-dialog[open]")!;
    const fileInput = dialog.querySelector<HTMLInputElement>("input.user-avatar-file-input")!;
    const pngFile = new File([makePngBytes(55)], "me.png", { type: "image/png" });
    await act(async () => {
      selectFile(fileInput, pngFile);
    });
    await vi.waitFor(async () => {
      await flush();
      expect(dialog.querySelector(".account-name-row img")).not.toBeNull();
    });

    // Custom avatar appears in Settings and rail button via blob: URL (never raw /api/v1/users/)
    const settingsImg = dialog.querySelector<HTMLImageElement>(".account-name-row img");
    const railImg = host.querySelector<HTMLImageElement>(".account-button img");
    expect(settingsImg?.src).toMatch(/^blob:/);
    expect(railImg?.src).toBe(settingsImg?.src);
    for (const img of document.querySelectorAll("img")) {
      expect(img.getAttribute("src") || "").not.toContain("/api/v1/users/");
    }

    // Reset to default -> returns to initial text everywhere
    await act(async () => dialog.querySelector<HTMLButtonElement>(".user-avatar-trigger")!.click());
    const resetBtn = dialog.querySelector<HTMLButtonElement>(".user-avatar-reset")!;
    await act(async () => resetBtn.click());
    await flush();
    expect(dialog.querySelector(".account-name-row img")).toBeNull();
    expect(host.querySelector(".account-button img")).toBeNull();
    expect(dialog.querySelector(".user-avatar-reset")).toBeNull();
  });

  it("refreshes user avatar immediately on SSE profile.updated event (update & clear)", async () => {
    localStorage.setItem("skiff.language", "zh");
    const png1 = makePngBytes(101);
    const sha1 = bytesToHex(sha256(png1));
    const png2 = makePngBytes(202);
    const sha2 = bytesToHex(sha256(png2));
    const baseState: Workspace = {
      ...previewSeed("zh"),
      account: { user_id: "usr-live", name: "林风", email: "lin@example.com" },
      profile: {
        user_id: "usr-live",
        avatar_url: `/api/v1/users/usr-live/avatar/${sha1}`,
        avatar_sha256: sha1,
        avatar_updated_at: "2026-12-10T10:00:00Z",
      },
    };
    let currentState = baseState;
    let emitEvent!: (event?: WorkspaceEvent) => void;
    const syncSpy = vi.fn(async () => currentState);
    const readUserAvatar = vi.fn(async (_uid: string, sha: string) =>
      new Blob([sha === sha1 ? png1 : png2], { type: "image/png" }),
    );

    harness.apiOverride = {
      ...createPreviewCloud(undefined,()=>{}).api,
      ...previewDeviceTools(()=>[],()=>{}),
      tokenUsage: async () => ({bots:[],nodes:[]}),
      mcp: previewMcp(),
      secrets: previewSecrets(),
      mode: "remote",
      load: vi.fn(async () => currentState),
      sync: syncSpy,
      search: vi.fn(async () => ({
        query: "",
        terms: [],
        scope: "all" as const,
        messages: [],
        sessions: [],
        projects: [],
        counts: { messages: 0, sessions: 0, projects: 0 },
        has_more: { messages: false, sessions: false, projects: false },
      })),
      listWorkspaceTasks: vi.fn(async () => ({ tasks: [], activities: [] })),
      listProjectTasks: vi.fn(async () => ({ tasks: [], activities: [] })),
      reopenProjectTask: vi.fn(async () => currentState),
      listProjectActiveTasks: vi.fn(async () => []),
      listRecommendedSkills: vi.fn(async () => []),
      getRecommendedSkill: vi.fn(async () => { throw Error("unused"); }),
      installRecommendedSkill: vi.fn(async () => { throw Error("unused"); }),
      chatResources: vi.fn(async () => ({ accounts: [], chat: null })),
      triggerNodeUpdate: vi.fn(),
      manageNodeCLI: vi.fn(),
      probeNodeAgents: vi.fn(async () => []),
      resetCredits: vi.fn(async () => ({ available_count: 0, credits: [] })),
      consumeResetCredit: vi.fn(async () => ({ outcome: "noCredit" as const })),
      listBotConnectors: vi.fn(async () => []),
      createBotConnector: vi.fn(async () => { throw Error("unused"); }),
      updateBotConnector: vi.fn(async () => { throw Error("unused"); }),
      deleteBotConnector: vi.fn(async () => {}),
      getBotConnectorStatus: vi.fn(async () => { throw Error("unused"); }),
      testBotConnector: vi.fn(async () => { throw Error("unused"); }),
      rotateBotConnectorSecret: vi.fn(async () => { throw Error("unused"); }),
      subscribe: vi.fn((_uid, signal, onChange) => new Promise<void>(resolve => {
        emitEvent = onChange;
        signal.addEventListener("abort", () => resolve(), { once: true });
      })),
      mutate: vi.fn(async () => currentState),
      cancelWorker: vi.fn(async () => {}),
      cancelCollaboration: vi.fn(async () => {}),
      prepareSession: vi.fn(async () => { throw Error("unused"); }),
      uploadCloudFile: vi.fn(async () => { throw Error("unused"); }),
      uploadAttachment: vi.fn(async () => { throw Error("unused"); }),
      deleteAttachment: vi.fn(async () => {}),
      attachmentContent: vi.fn(async () => new Blob()),
      send: vi.fn(async () => currentState),
      readUserAvatar,
      uploadUserAvatar: vi.fn(async () => currentState.profile!),
      deleteUserAvatar: vi.fn(async () => ({ user_id: "usr-live", avatar_url: null, avatar_sha256: null, avatar_updated_at: null })),
      getProfile: vi.fn(async () => currentState.profile!),
    };

    await act(async () => { root.render(<App />); });
    await flush();

    // Initial avatar loaded through authenticated readUserAvatar
    const initialSrc = host.querySelector<HTMLImageElement>(".account-button img")?.src;
    expect(initialSrc).toMatch(/^blob:test-avatar-/);
    expect(readUserAvatar).toHaveBeenCalledWith("usr-live", sha1, expect.any(AbortSignal));

    // Another tab updates avatar -> SSE profile.updated arrives
    currentState = {
      ...baseState,
      profile: {
        user_id: "usr-live",
        avatar_url: `/api/v1/users/usr-live/avatar/${sha2}`,
        avatar_sha256: sha2,
        avatar_updated_at: "2026-12-10T10:05:00Z",
      },
    };
    await act(async () => {
      emitEvent({
        event_id: "evt-prof-1",
        type: "profile.updated",
        user_id: "usr-live",
        resource_type: "profile",
        resource_id: "usr-live",
        occurred_at: "2026-12-10T10:05:00Z",
        payload: { operation: "update" },
      });
      await new Promise(resolve => setTimeout(resolve, 260));
    });
    await flush();

    expect(syncSpy).toHaveBeenCalledWith(expect.objectContaining({ domains: expect.arrayContaining(["profile"]) }));
    const updatedSrc = host.querySelector<HTMLImageElement>(".account-button img")?.src;
    expect(updatedSrc).toMatch(/^blob:test-avatar-/);
    expect(updatedSrc).not.toBe(initialSrc);
    expect(revokedUrls).toContain(initialSrc);

    // Another tab clears avatar -> SSE profile.updated clears image and revokes previous blob
    currentState = {
      ...baseState,
      profile: {
        user_id: "usr-live",
        avatar_url: null,
        avatar_sha256: null,
        avatar_updated_at: null,
      },
    };
    await act(async () => {
      emitEvent({
        event_id: "evt-prof-2",
        type: "profile.updated",
        user_id: "usr-live",
        resource_type: "profile",
        resource_id: "usr-live",
        occurred_at: "2026-12-10T10:06:00Z",
        payload: { operation: "delete" },
      });
      await new Promise(resolve => setTimeout(resolve, 260));
    });
    await flush();

    expect(host.querySelector(".account-button img")).toBeNull();
    expect(host.querySelector(".account-button")?.textContent).toContain("林");
    expect(revokedUrls).toContain(updatedSrc);
  });
});
