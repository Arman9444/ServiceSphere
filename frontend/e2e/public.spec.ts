import { expect, test } from "./fixtures";
import { SERVICE } from "./support";

test.describe("public pages (signed out)", () => {
  test("home renders the hero and the natural-language search", async ({ page }) => {
    await page.goto("/");
    await expect(page.getByRole("heading", { level: 1, name: /Find services\.\s*Book smarter\./ })).toBeVisible();
    await expect(page.getByRole("img", { name: /sphere of orbiting service categories/ })).toBeVisible();
    const search = page.getByRole("search");
    await expect(search).toBeVisible();
    await expect(search.getByRole("textbox", { name: "Describe what you need" })).toBeVisible();
    await expect(search.getByRole("button", { name: "Find providers" })).toBeVisible();
    // Server-rendered categories and popular services come from the API.
    await expect(page.getByRole("heading", { name: "What needs fixing today?" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Booked most by your neighbours." })).toBeVisible();
  });

  test("searching “AC not cooling in Mirpur” shows matching services", async ({ page }) => {
    await page.goto("/");
    const box = page.getByRole("textbox", { name: "Describe what you need" });
    await box.fill("AC not cooling in Mirpur");
    await page.getByRole("search").getByRole("button", { name: "Find providers" }).click();

    await expect(page).toHaveURL(/\/services\?q=AC(\+|%20)not(\+|%20)cooling(\+|%20)in(\+|%20)Mirpur/);
    await expect(page.getByRole("heading", { level: 2, name: /Results for “AC not cooling in Mirpur”/ })).toBeVisible();
    const results = page.getByRole("region", { name: /Results for/ });
    await expect(results.getByText(/^\d+ services/)).toBeVisible();
    const cards = results.getByRole("article");
    expect(await cards.count()).toBeGreaterThan(0);
    await expect(cards.first().getByRole("heading", { level: 3 })).toContainText(/AC/);
    await expect(results.getByRole("link", { name: new RegExp(SERVICE.title) })).toBeVisible();
  });

  test("a service page shows the price in taka and real free slots", async ({ page }) => {
    await page.goto(`/services/${SERVICE.slug}`);
    await expect(page.getByRole("heading", { level: 1, name: SERVICE.title })).toBeVisible();
    const booking = page.getByRole("complementary", { name: "Book this service" });
    await expect(booking).toContainText(/৳\s?[\d,]+/);
    // Next available days, each linking to the booking flow with times listed.
    const days = booking.getByRole("link", { name: /\d{1,2}:\d{2}/ });
    await expect(days.first()).toBeVisible();
    await expect(days.first()).toHaveAttribute("href", new RegExp(`/services/${SERVICE.slug}/book\\?date=\\d{4}-\\d{2}-\\d{2}`));
    await expect(booking.getByRole("link", { name: "Book a time" })).toBeVisible();
  });

  test("an unknown service shows the 404 page", async ({ page }) => {
    const res = await page.goto("/services/e2e-this-service-does-not-exist");
    expect(res?.status()).toBe(404);
    await expect(page.getByText(/could not be found/i)).toBeVisible();
  });

  test("help answers the cancellation-policy question with a citation", async ({ page }) => {
    await page.goto("/help");
    await page.getByRole("textbox", { name: "Ask a question about ServiceSphere policies" }).fill("What is the cancellation policy?");
    const answered = page.waitForResponse((r) => r.url().includes("/api/v1/knowledge/ask") && r.request().method() === "POST");
    await page.getByRole("button", { name: "Ask", exact: true }).click();
    expect((await answered).status()).toBe(200);

    const turn = page.getByRole("article").filter({ hasText: "What is the cancellation policy?" });
    await expect(turn.getByText(/refund/i).first()).toBeVisible();
    // Inline numbered citation that links to its source…
    const cite = turn.getByRole("link", { name: /^Source \d+$/ }).first();
    await expect(cite).toBeVisible();
    const href = await cite.getAttribute("href");
    expect(href).toMatch(/^#q\d+-cite-\d+$/);
    // …and the source itself, listed under "Sources".
    const source = turn.locator(href!);
    await expect(source).toBeVisible();
    await expect(source).toContainText(/cancel/i);
    await expect(turn.getByText("Smart rules")).toBeVisible();
  });
});
