import { afterEach, expect, it, vi } from "vitest";

afterEach(() => {vi.unstubAllEnvs(); vi.resetModules();});

it.each([false,true])("uses the same-origin backend by default (production %s)", async prod => {
  vi.stubEnv("PROD", prod);
  vi.stubEnv("VITE_API_BASE", "");
  vi.stubEnv("VITE_MODE", "");
  const {isPreviewMode} = await import("./api/mode");
  expect(isPreviewMode()).toBe(false);
  vi.stubEnv("VITE_MODE", "preview");
  expect(isPreviewMode()).toBe(true);
});

it.each(["/", "/teams/pai/"])("keeps the workspace and operations under %s", async base => {
  vi.stubEnv("BASE_URL", base);
  const { basePath, operationsPath, callbackPath, isOperations } = await import("./routes");
  expect(basePath).toBe(base);
  expect(operationsPath).toBe(base + "operations/");
  expect(callbackPath).toBe(base + "callback");
  for (const suffix of ["operations", "operations/", "operations/panel"]) expect(isOperations(base + suffix)).toBe(true);
  for (const suffix of ["", "callback", "operations-log", "login/"]) expect(isOperations(base + suffix)).toBe(false);
});
