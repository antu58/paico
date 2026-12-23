import { describe, expect, it } from "vitest";
import { cleanClientError } from "./clientErrors";

it("explains agent startup failures for both the code and legacy message", () => {
  for (const error of [{code:"CLI_NOT_FOUND"}, "智能体未安装或无法启动，请检查设备"]) {
    expect(cleanClientError(error, "zh")).toBe("智能体无法启动，请在设备上检查是否已启用。");
    expect(cleanClientError(error, "en")).toBe("The agent couldn’t start. Check that it’s enabled on the device.");
  }
});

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
