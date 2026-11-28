import { describe, expect, test } from "bun:test";

import { clientLogo, systemLabel } from "./client-apps";

describe("clientLogo", () => {
  test("finds a client by the catalogue's spelling of its name", () => {
    expect(clientLogo("Happ")).toBe("/clients/happ.webp");
    expect(clientLogo("INCY")).toBe("/clients/incy.webp");
    expect(clientLogo(" Hiddify ")).toBe("/clients/hiddify.webp");
    expect(clientLogo("v2RayTun")).toBe("/clients/v2raytun.webp");
  });

  test("has nothing for a client it does not carry", () => {
    expect(clientLogo("Some Other Client")).toBeUndefined();
    expect(clientLogo("")).toBeUndefined();
  });
});

describe("systemLabel", () => {
  test.each([
    ["iOS", "27.2.1", "iOS 27.2.1"],
    ["Android", "16", "Android 16"],
    ["Windows", "10_10.0.19045", "Windows 10"],
    ["Windows 11", "10.0", "Windows 11"],
    ["macOS", "", "macOS"],
    ["", "16", ""],
    [undefined, undefined, ""],
  ])("%s + %s", (platform, version, expected) => {
    expect(systemLabel(platform, version)).toBe(expected);
  });
});
