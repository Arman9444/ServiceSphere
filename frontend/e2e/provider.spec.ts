import { expect, test } from "./fixtures";
import { storageStateFor, waitForContent } from "./support";

test.use({ storageState: storageStateFor("provider") });

test.describe("provider workspace", () => {
  test("dashboard renders the provider's own data", async ({ page }) => {
    await page.goto("/provider");
    await expect(page.getByRole("heading", { level: 1, name: /CoolBreeze AC Care/ })).toBeVisible();
    await expect(page.getByRole("heading", { name: /^Pending requests/ })).toBeVisible();
    await waitForContent(page);
    await expect(page.getByText(/is not available on this server yet/)).toHaveCount(0);
    await expect(page.getByRole("link", { name: /Analytics & forecast/ })).toBeVisible();
  });

  test("analytics renders actual vs predicted, with the forecast labelled as predicted", async ({ page }) => {
    await page.goto("/provider/analytics");
    await expect(page.getByRole("heading", { level: 1, name: /What happened, and what might happen/ })).toBeVisible();
    await waitForContent(page);

    // The Panel <section> that holds the bookings forecast (innermost section around its heading).
    const panel = page.locator("section").filter({ has: page.getByRole("heading", { name: "Bookings: actual vs predicted" }) }).last();
    await expect(page.getByRole("heading", { name: "Bookings: actual vs predicted" })).toBeVisible();
    const chart = page.getByRole("figure", { name: /dashed line is the forecast/ });
    await expect(chart).toBeVisible();
    // Recharts drew an SVG chart…
    await expect(chart.locator("svg.recharts-surface").first()).toBeVisible();
    // …with a legend that separates actual from predicted values,
    await expect(panel.getByText("Predicted", { exact: true }).first()).toBeVisible();
    await expect(panel.getByText("Actual", { exact: true }).first()).toBeVisible();
    await expect(panel.getByText(/onward are predictions, not bookings that exist/)).toBeVisible();
    // …and the forecast KPIs carry a "Predicted" tag.
    await expect(page.getByText("Next week").locator("..").getByText("Predicted")).toBeVisible();

    // The table view exposes the same numbers with a "Predicted" column.
    await chart.getByRole("button", { name: "Table" }).click();
    await expect(chart.getByRole("columnheader", { name: "Predicted" })).toBeVisible();
  });
});
