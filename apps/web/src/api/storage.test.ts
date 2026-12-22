import { expect, it } from "vitest";
import { formatStorage, quotaErrorMessage } from "./storage";

it("formats binary storage units", () => {
  expect(formatStorage(5 * 1024 ** 3)).toBe("5.0 GB");
  expect(formatStorage(Math.round(1.2*1024**2))).toBe("1.2 MB");
  expect(formatStorage(0)).toBe("0 B");
});
it("localizes quota errors and preserves unrelated errors", () => {
  expect(quotaErrorMessage("CLOUD_STORAGE_QUOTA_EXCEEDED","zh")).toContain("清理");
  expect(quotaErrorMessage("CLOUD_STORAGE_QUOTA_EXCEEDED","en")).toContain("Free up");
  expect(quotaErrorMessage("OTHER","zh")).toBeUndefined();
});
