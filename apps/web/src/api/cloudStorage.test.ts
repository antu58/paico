import { expect, it } from "vitest";
import { defaultCloudQuotaBytes, formatStorage, quotaErrorMessage, storageSummary, storageTone } from "./cloudStorage";

it("formats binary storage units with a readable quota", () => {
  expect(formatStorage(defaultCloudQuotaBytes)).toBe("5.0 GB");
  expect(formatStorage(Math.round(1.2*1024**2))).toBe("1.2 MB");
  expect(formatStorage(0)).toBe("0 B");
});
it("warns at 85% and marks full at 100%", () => {
  expect(storageTone(84,100)).toBe("normal");
  expect(storageTone(85,100)).toBe("warning");
  expect(storageTone(100,100)).toBe("full");
  expect(storageTone(101,100)).toBe("full");
});
it("localizes quota errors and preserves unrelated errors", () => {
  expect(quotaErrorMessage("CLOUD_STORAGE_QUOTA_EXCEEDED","zh")).toContain("清理");
  expect(quotaErrorMessage("CLOUD_STORAGE_QUOTA_EXCEEDED","en")).toContain("Free up");
  expect(quotaErrorMessage("OTHER","zh")).toBeUndefined();
});

it("does not invent storage when a cloud snapshot is missing or invalid",()=>{
  expect(storageSummary(undefined,"zh")).toBe("云空间用量暂不可用");
  expect(storageSummary({quota_bytes:100,used_bytes:NaN,bot_used_bytes:0,worker_used_bytes:0,free_bytes:100},"en")).toBe("Storage usage unavailable");
});
