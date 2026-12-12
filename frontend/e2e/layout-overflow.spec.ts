import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures";
import { expectNoHorizontalOverflow, SERVICE, storageStateFor, waitForContent } from "./support";

/**
 * No page may scroll sideways: document.documentElement.scrollWidth <= window.innerWidth.
 * The mobile-360 project runs this at 360×740 (the point of the check); the desktop project
 * runs it at 1280 px as well.
 */

const PAGES: { name: string; path: string; ready: (page: Page) => Promise<void> }[] = [
  {
    name: "home",
    path: "/",
    ready: async (page) => {
      await expect(page.getByRole("heading", { level: 1, name: /Find services/ })).toBeVisible();
    },
  },
  {
    name: "search",
    path: "/services?q=AC%20not%20cooling%20in%20Mirpur",
    ready: async (page) => {
      await expect(page.getByRole("region", { name: /Results for/ }).getByRole("article").first()).toBeVisible();
    },
  },
  {
    name: "service detail",
    path: `/services/${SERVICE.slug}`,
    ready: async (page) => {
      await expect(page.getByRole("heading", { level: 1, name: SERVICE.title })).toBeVisible();
      await expect(page.getByRole("heading", { name: "Similar services" })).toBeVisible();
    },
  },
  {
    name: "login",
    path: "/login",
    ready: async (page) => {
      await expect(page.getByRole("heading", { level: 1, name: /Sign in/ })).toBeVisible();
    },
  },
];

test.describe("no horizontal overflow", () => {
  for (const p of PAGES) {
    test(`${p.name}`, async ({ page }) => {
      await page.goto(p.path);
      await p.ready(page);
      await waitForContent(page);
      await expectNoHorizontalOverflow(page, p.name);
    });
  }

  test.describe("signed in", () => {
    test.use({ storageState: storageStateFor("customer") });
    test("customer dashboard", async ({ page }) => {
      await page.goto("/dashboard");
      await expect(page.getByRole("heading", { level: 1, name: /Ayesha/ })).toBeVisible();
      await waitForContent(page);
      await expectNoHorizontalOverflow(page, "dashboard");
    });
  });
});
