import { describe, expect, test } from "bun:test";

import { browserDeviceFrame, deviceFrame } from "./device-frame";

const phone = (face: string, size = "regular", boxy = false) => ({
  boxy,
  face,
  shape: "phone",
  size,
});

describe("deviceFrame", () => {
  // Models as VPN clients report them, taken from what customers connect.
  test.each([
    ["iOS", "iPhone 15 Pro Max", phone("island", "large")],
    ["iOS", "iPhone 17", phone("island")],
    ["iOS", "iPhone Air", phone("island")],
    ["iOS", "iPhone 14 Pro", phone("island")],
    ["iOS", "iPhone 14", phone("notch")],
    ["iOS", "iPhone 14 Plus", phone("notch", "large")],
    ["iOS", "iPhone 13 mini", phone("notch", "small")],
    ["iOS", "iPhone 16e", phone("notch")],
    ["iOS", "iPhone 11", phone("notch-wide")],
    ["iOS", "iPhone 12 Pro Max", phone("notch-wide", "large")],
    ["iOS", "iPhone X", phone("notch-wide")],
    ["iOS", "iPhone Xs Max", phone("notch-wide", "large")],
    ["iOS", "iPhone 8 Plus", phone("home", "large")],
    ["iOS", "iPhone SE (2nd generation)", phone("home", "small")],
    ["iOS", "iPhone 6s", phone("home")],
    // A hardware identifier, not a name: drawn as the current design.
    ["iOS", "iPhone19,3", phone("island")],
    ["iOS", "", phone("island")],
    ["Android", "samsung SM-S938B", phone("punch", "large", true)],
    ["Android", "SM-S711B", phone("punch")],
    ["Android", "samsung SM-A366E", phone("punch")],
    ["Android", "Xiaomi 23127PN0CG", phone("punch")],
    ["Android", "M2101K7BNY", phone("punch")],
    ["Android", "HONOR LLY-NX1", phone("pill-corner")],
    ["Android", "realme RMX3760", phone("punch-corner")],
    ["Android", "RMX3231", phone("punch-corner")],
    ["Android", "TECNO CM5", phone("punch-corner")],
    ["Android", "", phone("punch")],
  ])("%s · %s is a phone", (platform, model, expected) => {
    expect(deviceFrame(platform, model)).toEqual(expected as never);
  });

  test.each([
    ["iPadOS", "iPad (9th generation)", { home: true, shape: "tablet" }],
    ["iPadOS", "iPad (A16)", { home: false, shape: "tablet" }],
    ["iPadOS", "iPad Pro (10.5-inch)", { home: true, shape: "tablet" }],
    [
      "macOS (Designed for iPad)",
      "iPad Pro (12.9-inch) (3rd generation)",
      { home: false, shape: "tablet" },
    ],
    ["Android", "SM-X710", { home: false, shape: "tablet" }],
    ["Android", "TB336FU", { home: false, shape: "tablet" }],
    ["Android", "SM-F956B", { shape: "fold" }],
    ["Android", "SM-F741B", { shape: "flip" }],
    ["Android", "motorola razr 50 ultra", { shape: "flip" }],
    ["Android", "Quest 3S", { shape: "headset" }],
    ["AndroidTV", "Smart TV Pro", { shape: "tv" }],
    ["AndroidTV", "MiTV-AFKR0", { shape: "tv" }],
    ["Android", "TCL Smart TV Pro", { shape: "tv" }],
    ["tvOS", "Apple TV 4K", { shape: "tv" }],
    ["macOS", "Mac", { notch: true, shape: "laptop" }],
    ["macOS", "MacBook", { notch: true, shape: "laptop" }],
    ["Mac OS X", "Mac OS X aarch64", { notch: true, shape: "laptop" }],
    ["macOS", "iMac", { chin: true, shape: "desktop" }],
    ["Windows 11", "Windows 11 amd64", { notch: false, shape: "laptop" }],
    ["Windows", "DESKTOP-EXAMPLE_x86_64", { chin: false, shape: "desktop" }],
    ["Windows", "LAPTOP-EXAMPLE_x86_64", { notch: false, shape: "laptop" }],
    ["Linux", "Linux amd64", { notch: false, shape: "laptop" }],
  ])("%s · %s", (platform, model, expected) => {
    expect(deviceFrame(platform, model)).toEqual(expected as never);
  });

  test("a device that reported nothing is the plainest phone", () => {
    expect(deviceFrame(undefined, undefined)).toEqual(phone("punch") as never);
  });
});

describe("browserDeviceFrame", () => {
  test.each([
    [
      "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148",
      0,
      phone("island"),
    ],
    [
      "Mozilla/5.0 (Linux; Android 15; SM-S938B) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36",
      5,
      phone("punch", "large", true),
    ],
    [
      "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36",
      5,
      phone("punch"),
    ],
    [
      "Mozilla/5.0 (Linux; Android 14; SM-X710) AppleWebKit/537.36 Chrome/131.0 Safari/537.36",
      5,
      { home: false, shape: "tablet" },
    ],
    [
      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15",
      5,
      { home: false, shape: "tablet" },
    ],
    [
      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0 Safari/537.36",
      0,
      { notch: true, shape: "laptop" },
    ],
    [
      "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0 Safari/537.36",
      0,
      { notch: false, shape: "laptop" },
    ],
  ])("%s", (agent, touchPoints, expected) => {
    expect(browserDeviceFrame(agent, touchPoints)).toEqual(expected as never);
  });
});
