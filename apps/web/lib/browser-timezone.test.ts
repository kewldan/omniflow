/// <reference types="bun" />
import { describe, expect, test } from "bun:test";

import { zoneToAdopt } from "./browser-timezone";

describe("zoneToAdopt", () => {
  test.each([
    ["UTC", "Europe/Moscow", "Europe/Moscow"],
    ["", "Asia/Tashkent", "Asia/Tashkent"],
    [undefined, "Europe/Berlin", "Europe/Berlin"],
    ["Etc/UTC", "Europe/Moscow", "Europe/Moscow"],
  ])("adopts the browser zone over %p", (stored, detected, want) => {
    expect(zoneToAdopt(stored, detected)).toBe(want);
  });

  test.each([
    ["Europe/Moscow", "Asia/Tashkent"],
    ["UTC", "UTC"],
    ["UTC", ""],
    ["UTC", undefined],
    ["UTC", "Not/AZone"],
  ])("keeps %p when the browser says %p", (stored, detected) => {
    expect(zoneToAdopt(stored, detected)).toBeNull();
  });
});
