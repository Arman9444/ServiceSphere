import type { Page, TestInfo } from "@playwright/test";
import { expect, test } from "./fixtures";
import { expectNoSeriousA11yViolations, SERVICE, storageStateFor, waitForContent } from "./support";

/**
 * axe-core on the main screens, at both project viewports. Fails on `serious`/`critical`
 * violations; no rules are disabled.
 */

const SEARCH = "/services?q=AC%20not%20cooling%20in%20Mirpur";

type Check = { name: string; path: string; ready: (page: Page) => Promise<void> };

const PUBLIC: Check[] = [
  {
    name: "home",
    path: "/",
    ready: async (page) => {
      await expect(page.getByRole("heading", { level: 1, name: /Find services/ })).toBeVisible();
    },
  },
  {
    name: "services-search",
    path: SEARCH,
    ready: async (page) => {
      await expect(page.getByRole("region", { name: /Results for/ }).getByRole("article").first()).toBeVisible();
    },
  },
  {
    name: "service-detail",
    path: `/services/${SERVICE.slug}`,
    ready: async (page) => {
      await expect(page.getByRole("heading", { level: 1, name: SERVICE.title })).toBeVisible();
      await expect(page.getByRole("complementary", { name: "Book this service" }).getByRole("link", { name: /\d:\d{2}/ }).first()).toBeVisible();
      await expect(page.getByRole("heading", { name: "Similar services" })).toBeVisible();
    },
  },
  {
    name: "login",
    path: "/login",
    ready: async (page) => {
      await expect(page.getByRole("heading", { level: 1, name: /Sign in/ })).toBeVisible();
      await expect(page.getByText("Demo accounts (development server)")).toBeVisible();
    },
  },
];

const SIGNED_IN: Record<"customer" | "provider" | "admin", Check[]> = {
  customer: [
    {
      name: "customer-dashboard",
      path: "/dashboard",
      ready: async (page) => {
        await expect(page.getByRole("heading", { level: 1, name: /Ayesha/ })).toBeVisible();
      },
    },
    {
      name: "assistant",
      path: "/assistant",
      ready: async (page) => {
        await expect(page.getByRole("heading", { level: 1, name: "Describe it in your own words" })).toBeVisible();
        await expect(page.getByRole("button", { name: /My AC is not cooling/ })).toBeVisible();
      },
    },
  ],
  provider: [
    {
      name: "provider-dashboard",
      path: "/provider",
      ready: async (page) => {
        await expect(page.getByRole("heading", { level: 1, name: /CoolBreeze AC Care/ })).toBeVisible();
      },
    },
  ],
  admin: [
    {
      name: "admin-overview",
      path: "/admin",
      ready: async (page) => {
        await expect(page.getByRole("heading", { level: 1, name: "Platform overview" })).toBeVisible();
      },
    },
  ],
};

async function check(page: Page, c: Check, testInfo: TestInfo) {
  await page.goto(c.path);
  await c.ready(page);
  await waitForContent(page);
  await expectNoSeriousA11yViolations(page, testInfo, c.name);
}

test.describe("accessibility: public pages", () => {
  for (const c of PUBLIC) {
    test(`${c.name} has no serious or critical axe violations`, async ({ page }, testInfo) => {
      await check(page, c, testInfo);
    });
  }
});

for (const role of ["customer", "provider", "admin"] as const) {
  test.describe(`accessibility: ${role} pages`, () => {
    test.use({ storageState: storageStateFor(role) });
    for (const c of SIGNED_IN[role]) {
      test(`${c.name} has no serious or critical axe violations`, async ({ page }, testInfo) => {
        await check(page, c, testInfo);
      });
    }
  });
}
