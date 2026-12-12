import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures";
import { storageStateFor, waitForContent } from "./support";

test.use({ reducedMotion: "reduce" });

/** Running CSS animations / transitions that repeat forever. */
async function infiniteAnimations(page: Page) {
  return page.evaluate(() =>
    document
      .getAnimations()
      .filter((a) => a.playState === "running" && a.effect?.getComputedTiming().iterations === Infinity)
      .map((a) => {
        const target = (a.effect as KeyframeEffect | null)?.target as Element | null;
        const name = (a as CSSAnimation).animationName ?? a.constructor.name;
        const cls = target && typeof target.className === "string" ? target.className.split(/\s+/).slice(0, 4).join(".") : "";
        return `${name} on <${target?.tagName.toLowerCase() ?? "?"} class="${cls}">`;
      }),
  );
}

test.describe("prefers-reduced-motion: reduce", () => {
  test("the hero renders as a static composition and nothing animates forever", async ({ page }) => {
    await page.goto("/");
    // Sample while client components are still settling, then again once content is loaded.
    expect(await infiniteAnimations(page)).toEqual([]);
    await expect(page.getByRole("heading", { level: 1, name: /Find services/ })).toBeVisible();
    const hero = page.getByRole("img", { name: /sphere of orbiting service categories/ });
    await expect(hero).toBeVisible();
    // The static frame shows the matched node's label (opacity 1) instead of the travelling pulse.
    const label = hero.locator("g").filter({ has: page.locator("text", { hasText: /^MATCHED · / }) }).last();
    await expect(label).toHaveCSS("opacity", "1");
    await waitForContent(page);
    expect(await infiniteAnimations(page)).toEqual([]);
  });

  test("search results and the sign-in page have no infinite animations", async ({ page }) => {
    await page.goto("/services?q=AC%20not%20cooling%20in%20Mirpur");
    expect(await infiniteAnimations(page)).toEqual([]);
    await expect(page.getByRole("region", { name: /Results for/ }).getByRole("article").first()).toBeVisible();
    expect(await infiniteAnimations(page)).toEqual([]);

    await page.goto("/login");
    await expect(page.getByRole("heading", { level: 1, name: /Sign in/ })).toBeVisible();
    expect(await infiniteAnimations(page)).toEqual([]);
  });

  test.describe("control", () => {
    test.use({ reducedMotion: "no-preference" });
    test("without the preference the hero's pulse ring does loop (so the detector can see it)", async ({ page }) => {
      await page.goto("/");
      await expect(page.getByRole("img", { name: /sphere of orbiting service categories/ })).toBeVisible();
      await expect.poll(async () => (await infiniteAnimations(page)).join("\n")).toContain("pulse-ring");
    });
  });

  test.describe("signed in", () => {
    test.use({ storageState: storageStateFor("customer") });
    test("the dashboard (live status dots, loaders) has no infinite animations", async ({ page }) => {
      await page.goto("/dashboard");
      expect(await infiniteAnimations(page)).toEqual([]);
      await expect(page.getByRole("heading", { level: 1, name: /Ayesha/ })).toBeVisible();
      await waitForContent(page);
      expect(await infiniteAnimations(page)).toEqual([]);
    });
  });
});
