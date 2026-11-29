import { expect, test } from "@playwright/test";

/**
 * The customer panel's access boundary, from the browser.
 *
 * A route test can prove the API refuses an unauthenticated request. Only a
 * browser can prove that the refusal lands the customer on something they can
 * act on rather than a blank screen, and that nothing behind the session gate
 * paints subscription data before the session is known.
 *
 * The authenticated journeys need a seeded customer with a Remnawave user behind
 * it. That fixture belongs with the integration harness rather than here, and it
 * is tracked as verification debt rather than quietly skipped.
 */

const SUBSCRIPTION = "/account/subscriptions/2f1c0c2e-0000-4000-8000-000000000000";
const ID = "2f1c0c2e-0000-4000-8000-000000000000";

const ACCOUNT_ROUTES = [
  "/account",
  "/account/devices",
  "/account/profile",
  "/account/security",
  SUBSCRIPTION,
  `${SUBSCRIPTION}/connect`,

  // v0.10. Each of these can show what somebody bought, what they asked
  // support, who they invited, or what they are owed, so every one of them has
  // to refuse an anonymous visitor exactly as the v0.9 routes do. They are
  // enumerated rather than sampled because they are mounted by four separate
  // functions, and a group that lost its gate would be a whole area exposed.
  "/account/store",
  `/account/store/${ID}`,
  "/account/checkout",
  "/account/orders",
  `/account/orders/${ID}`,
  "/account/wallet",
  "/account/shop",
  `/account/shop/${ID}`,
  "/account/shop/orders",
  `/account/shop/orders/${ID}`,
  "/account/support",
  "/account/support/new",
  `/account/support/${ID}`,
  "/account/news",
  "/account/preferences",
  "/account/referrals",
  "/account/bonuses",
  "/account/bonuses/loyalty",
  "/account/privacy",
];

test.describe("customer account access", () => {
  test("every account route refuses an anonymous visitor", async ({ page }) => {
    // The API answers 401 for a request with no session cookie. It is stubbed
    // here so the suite exercises the signed-out branch deterministically
    // without needing a running backend, which is the same reason the admin
    // suite stops at the sign-in boundary.
    await page.route("**/v1/account/me", (route) =>
      route.fulfill({
        status: 401,
        contentType: "application/problem+json",
        body: JSON.stringify({
          type: "https://omniflow.dev/problems/unauthenticated",
          title: "Unauthorized",
          status: 401,
        }),
      }),
    );

    for (const route of ACCOUNT_ROUTES) {
      await page.goto(route);

      // The edge gate (proxy.ts) sends a visitor with no session cookie to the
      // sign-in screen before any panel markup is generated. The screen's
      // heading is what it offers; the methods under it depend on what the
      // installation configured, so none of them is asserted by name.
      await expect(page).toHaveURL(/\/account\/sign-in/);
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();

      // Nothing behind the gate may appear: no subscription card, no device
      // list, no tab bar into the rest of the panel.
      await expect(page.getByRole("navigation", { name: /sections|разделы/i })).toHaveCount(0);

      // The path the visitor was on travels with them, so signing in returns
      // them to it rather than to the dashboard. The dashboard itself needs no
      // marker: it is where sign-in lands anyway.
      await expect(page).toHaveURL(
        (url) =>
          url.pathname === "/account/sign-in" &&
          url.searchParams.get("next") === (route === "/account" ? null : route),
      );
    }
  });

  test("the sign-in page says what it offers", async ({ page }) => {
    await page.goto("/account/sign-in");
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  });

  test("a failed round trip explains itself instead of failing silently", async ({ page }) => {
    await page.goto("/account/sign-in?error=link_invalid");

    // Scoped to the page body: the toast region is also an alert, and a bare
    // role lookup would match both.
    const message = page.locator("main").getByRole("alert");
    await expect(message).toBeVisible();
    // The copy has to name a next step. "Something went wrong" leaves a customer
    // with a dead link and nowhere to go.
    await expect(message).toContainText(/expired|used|истекла|использована/i);
  });

  test("no customer cookie is readable from script", async ({ context, page }) => {
    await page.goto("/account/sign-in");
    for (const cookie of await context.cookies()) {
      // Both spellings: the API drops the `__Host-` prefix when the cookie is
      // not `Secure`, because a browser rejects that combination outright.
      // Matching only the prefixed name would quietly assert nothing on the
      // plain-HTTP stack this suite runs against.
      if (!/^(__Host-)?omniflow_account/.test(cookie.name)) {
        continue;
      }
      expect(cookie.httpOnly, `${cookie.name} is readable from script`).toBe(true);
      expect(cookie.sameSite, `${cookie.name} has no SameSite policy`).not.toBe("None");
      // A `__Host-` name is a promise about the attributes beside it. If the two
      // ever drift apart the cookie stops being delivered at all.
      expect(
        cookie.name.startsWith("__Host-"),
        `${cookie.name} must carry the __Host- prefix only when Secure`,
      ).toBe(cookie.secure);
    }
  });

  test("the front door goes straight to the account", async ({ page }) => {
    // No landing page in between: a signed-out visitor is on sign-in at once.
    await page.goto("/");
    await expect(page).toHaveURL(/\/account\/sign-in/);
  });
});
