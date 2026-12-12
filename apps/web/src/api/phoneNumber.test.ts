import { expect, it } from "vitest";
import { defaultPhoneRegion, phoneIdentifier, phoneRegions, splitPhoneInput } from "./phoneNumber";

it("uses the Identity canonical mainland mobile identifier", () => {
  expect(phoneIdentifier({region: defaultPhoneRegion, number: "138 0013-8000"})).toBe("13800138000");
  expect(phoneIdentifier(splitPhoneInput("+86 138 0013 8000"))).toBe("13800138000");
  expect(phoneIdentifier(splitPhoneInput("+86 128 0013 8000"))).toBe("");
});

it("accepts international paste and normalizes a national trunk prefix where applicable", () => {
  const gb = phoneRegions.find(region => region.id === "GB")!;
  const italia = phoneRegions.find(region => region.id === "IT")!;
  expect(phoneIdentifier({region: gb, number: "07700 900123"})).toBe("+447700900123");
  expect(phoneIdentifier({region: italia, number: "02 1234 5678"})).toBe("+390212345678");
  expect(splitPhoneInput("+1 (202) 555-0123").region.id).toBe("US");
  expect(phoneIdentifier(splitPhoneInput("+1 (202) 555-0123"))).toBe("+12025550123");
  expect(phoneIdentifier(splitPhoneInput("+852 5123 4567"))).toBe("+85251234567");
  expect(phoneIdentifier({region: gb, number: "text07700900123"})).toBe("");
  expect(phoneIdentifier({region: gb, number: "0770"})).toBe("");
});
