import { describe, expect, it } from "vitest";
import { cleanClientError } from "./clientErrors";

describe("device rename errors", () => {
  it("explains invalid aliases in both languages", () => {
    const error = new Error("invalid device alias: maximum 60 characters");
    expect(cleanClientError(error, "zh")).toBe("设备名称最多 60 个字符，不能包含换行或控制字符。");
    expect(cleanClientError(error, "en")).toBe("Device names can have at most 60 characters and no line breaks or control characters.");
  });

  it("explains when a device was removed in another client", () => {
    expect(cleanClientError(new Error("device not found"), "zh")).toBe("该设备已不存在。");
    expect(cleanClientError(new Error("device not found"), "en")).toBe("This device no longer exists.");
  });
});

it("localizes missing Pai errors while retaining third-party connector messages", () => {
  expect(cleanClientError(new Error("bot not found"), "zh")).toBe("该派派已不存在。");
  expect(cleanClientError(new Error("bot not found"), "en")).toBe("This Pai no longer exists.");
  expect(cleanClientError(new Error("WeCom bot ID is required"), "en")).toBe("WeCom bot ID is required");
});
