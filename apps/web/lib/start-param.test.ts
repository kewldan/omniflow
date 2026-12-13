import { describe, expect, test } from "bun:test";

import { appLinkWith, launchTarget } from "./start-param";

describe("launchTarget", () => {
  test("opens a screen by name", () => {
    expect(launchTarget("store")).toEqual({ path: "/account/store" });
    expect(launchTarget("support")).toEqual({ path: "/account/support" });
  });

  test("reads the codes the bot reads from /start", () => {
    expect(launchTarget("ref_ABCDE12345")).toEqual({ referral: "ABCDE12345" });
    expect(launchTarget("coupon_GIFT_1-A")).toEqual({
      path: "/account/bonuses?code=GIFT_1-A",
    });
    expect(launchTarget("pay_2F1C0C2E-0000-4000-8000-000000000000")).toEqual({
      path: "/account/orders/2f1c0c2e-0000-4000-8000-000000000000",
    });
  });

  test("leaves everything else on the first screen", () => {
    for (const argument of [
      undefined,
      "",
      "c_stars_elite",
      "ref_",
      "pay_../../admin",
      "coupon_a/b",
      "../admin",
      "security/../../admin",
      "//evil.example",
      "constructor",
    ]) {
      expect(launchTarget(argument)).toEqual({});
    }
  });
});

describe("appLinkWith", () => {
  const appLink = "https://t.me/omniflow_bot?startapp=";

  test("puts the code in the link, and the link reads back", () => {
    const link = appLinkWith(appLink, "ref", "ABCDE12345");
    expect(link).toBe("https://t.me/omniflow_bot?startapp=ref_ABCDE12345");
    expect(launchTarget(new URL(link ?? "").searchParams.get("startapp"))).toEqual({
      referral: "ABCDE12345",
    });
  });

  test("offers no link without a main Mini App or a code that fits", () => {
    expect(appLinkWith(undefined, "ref", "ABCDE12345")).toBeNull();
    expect(appLinkWith(appLink, "coupon", "has space")).toBeNull();
    expect(appLinkWith(appLink, "ref", "")).toBeNull();
  });
});
