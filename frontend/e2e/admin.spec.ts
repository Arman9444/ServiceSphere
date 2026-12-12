import { expect, test } from "./fixtures";
import { storageStateFor, waitForContent } from "./support";

test.describe("admin console", () => {
  test.use({ storageState: storageStateFor("admin") });

  const PAGES = [
    { path: "/admin", heading: "Platform overview" },
    { path: "/admin/ai", heading: "AI insights" },
    { path: "/admin/fraud", heading: "Fraud & anomaly flags" },
    { path: "/admin/system", heading: "System" },
  ];

  for (const { path, heading } of PAGES) {
    test(`${path} renders`, async ({ page }) => {
      await page.goto(path);
      await expect(page).toHaveURL(new RegExp(`${path}$`));
      await expect(page.getByRole("heading", { level: 1, name: heading, exact: true })).toBeVisible();
      await waitForContent(page);
      await expect(page.getByText(/is not available on this server yet/)).toHaveCount(0);
      await expect(page.getByText(/We couldn['’]t load/)).toHaveCount(0);
      await expect(page.getByRole("navigation", { name: /Admin console|Quick navigation/ }).first()).toBeVisible();
    });
  }
});

test.describe("role protection", () => {
  test.use({ storageState: storageStateFor("customer") });

  test("a customer visiting /admin is redirected to their dashboard", async ({ page }) => {
    await page.goto("/admin");
    await expect(page).toHaveURL(/\/dashboard$/);
    await expect(page.getByRole("heading", { level: 1, name: /Ayesha/ })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Platform overview" })).toHaveCount(0);
  });
});
