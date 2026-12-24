import { expect, test } from "@playwright/test";

/**
 * Signing in again after a session expired in an open tab.
 *
 * The 401 that sent the person to the sign-in screen used to stay in the
 * client cache, so the first successful sign-in bounced straight back and only
 * the second one held. The API is stubbed: the subject is what the browser does
 * between the two answers. The cookie only has to exist, for the edge gate.
 */

function problem(status: number, code: string) {
  return {
    body: JSON.stringify({ status, title: code, type: `https://omniflow.dev/problems/${code}` }),
    contentType: "application/problem+json",
    status,
  };
}

test("an operator whose session expired signs in once", async ({ baseURL, context, page }) => {
  let signedIn = false;
  await context.addCookies([{ name: "omniflow_admin", url: baseURL, value: "stub" }]);
  await page.route("**/v1/**", (route) => route.fulfill(problem(404, "not_found")));
  await page.route("**/v1/panel/bootstrap", (route) =>
    route.fulfill({ json: { setupRequired: false } }),
  );
  await page.route("**/v1/panel/auth/session", (route) =>
    route.fulfill(
      signedIn
        ? {
            json: {
              account: {
                createdAt: "2026-01-01T00:00:00Z",
                displayName: "Operator",
                email: "operator@example.test",
                id: "00000000-0000-0000-0000-000000000001",
                locale: "en",
                roles: [],
                status: "active",
                timezone: "UTC",
                totpEnabled: false,
              },
              csrfToken: "stub",
              expiresAt: "2099-01-01T00:00:00Z",
              permissions: [],
              sessionId: "stub",
            },
          }
        : problem(401, "unauthenticated"),
    ),
  );
  await page.route("**/v1/panel/auth/login", (route) => {
    signedIn = true;
    return route.fulfill({ json: { challengeRequired: false, csrfToken: "stub" } });
  });

  await page.goto("/admin/security");
  await expect(page).toHaveURL(/\/admin\/login\?next=/);
  const email = page.locator('input[type="email"]');
  const password = page.locator('input[type="password"]');
  await email.fill("operator@example.test");
  await password.fill("a-password");

  const visited: string[] = [];
  page.on("framenavigated", (frame) => visited.push(new URL(frame.url()).pathname));
  await page.locator('form button[type="submit"]').click();

  await expect(page).toHaveURL(/\/admin\/security$/);
  // The bounce came right after the panel route opened, so arriving is not
  // enough: the panel has to draw, and nothing may have led back.
  await expect(page.getByRole("main")).toBeVisible();
  await page.waitForTimeout(1_000);
  expect(visited).not.toContain("/admin/login");
  await expect(page).toHaveURL(/\/admin\/security$/);
});

test("a customer whose session expired signs in once", async ({ baseURL, context, page }) => {
  let signedIn = false;
  await context.addCookies([{ name: "omniflow_account", url: baseURL, value: "stub" }]);
  await page.route("**/v1/**", (route) => route.fulfill(problem(404, "not_found")));
  await page.route("**/v1/account/me", (route) =>
    route.fulfill(
      signedIn
        ? {
            json: {
              customer: {
                id: "00000000-0000-0000-0000-000000000001",
                locale: "en",
                status: "active",
                timezone: "Europe/London",
              },
              session: {
                authMethod: "telegram",
                expiresAt: "2099-01-01T00:00:00Z",
                id: "stub",
                reauthenticationRequired: false,
              },
            },
          }
        : problem(401, "unauthenticated"),
    ),
  );
  await page.route("**/v1/account/auth/telegram/miniapp", (route) => {
    signedIn = true;
    return route.fulfill({ json: {} });
  });

  const visited: string[] = [];
  page.on("framenavigated", (frame) => visited.push(new URL(frame.url()).pathname));
  // Launch data in the fragment makes this a Mini App, which signs in on its
  // own at once, well within the cache's deduplication window.
  const user = JSON.stringify({ first_name: "Test", id: 1 });
  const launch = new URLSearchParams({
    auth_date: "1700000000",
    hash: "stub",
    signature: "stub",
    user,
  });
  const fragment = new URLSearchParams({
    tgWebAppData: launch.toString(),
    tgWebAppPlatform: "ios",
    tgWebAppThemeParams: "{}",
    tgWebAppVersion: "8.0",
  });
  await page.goto(`/account/profile#${fragment}`);

  await expect.poll(() => signedIn).toBe(true);
  await expect(page).toHaveURL(/\/account\/profile/);
  await page.waitForTimeout(1_000);
  await expect(page).toHaveURL(/\/account\/profile/);
  expect(visited.filter((path) => path === "/account/sign-in")).toHaveLength(1);
});
