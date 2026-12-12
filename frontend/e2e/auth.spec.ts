import { expect, test } from "./fixtures";
import { ACCOUNTS, DEMO_PASSWORD } from "./support";

// Serial: the failed attempt runs before the successful sign-in, which resets the
// account's failed-login counter on the API.
test.describe.configure({ mode: "serial" });

test.describe("authentication", () => {
  test("a protected page redirects to /login while signed out", async ({ page }) => {
    await page.goto("/dashboard");
    await expect(page).toHaveURL(/\/login\?next=%2Fdashboard$/);
    await expect(page.getByRole("heading", { level: 1, name: /Sign in to ServiceSphere/ })).toBeVisible();

    await page.goto("/bookings");
    await expect(page).toHaveURL(/\/login\?next=%2Fbookings$/);
  });

  test("a wrong password shows an error and stays on /login", async ({ page }) => {
    await page.goto("/login");
    await page.getByRole("textbox", { name: "Email" }).fill(ACCOUNTS.customer);
    await page.getByLabel(/^Password/).fill("not-the-right-password-42");
    const res = page.waitForResponse((r) => r.url().includes("/api/v1/auth/login"));
    await page.getByRole("button", { name: "Sign in" }).click();
    expect((await res).status()).toBe(401);

    await expect(page.getByRole("alert").filter({ hasText: "Email or password is incorrect." })).toBeVisible();
    await expect(page).toHaveURL(/\/login$/);
  });

  test("a customer signs in and lands on the dashboard", async ({ page }) => {
    await page.goto("/login");
    await page.getByRole("textbox", { name: "Email" }).fill(ACCOUNTS.customer);
    await page.getByLabel(/^Password/).fill(DEMO_PASSWORD);
    await page.getByRole("button", { name: "Sign in" }).click();

    await expect(page).toHaveURL(/\/dashboard$/);
    await expect(page.getByRole("heading", { level: 1, name: /Ayesha/ })).toBeVisible();
    await expect(page.getByRole("navigation", { name: /My ServiceSphere|Quick navigation/ }).first()).toBeVisible();
  });
});
