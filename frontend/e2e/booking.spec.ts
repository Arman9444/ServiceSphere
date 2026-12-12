import { expect, test } from "./fixtures";
import { apiWrite, SERVICE, storageStateFor } from "./support";

test.use({ storageState: storageStateFor("customer") });

test("customer books a future slot (pending), then cancels it", async ({ page }, testInfo) => {
  let bookingId: string | undefined;
  let cancelled = false;
  try {
    await page.goto(`/services/${SERVICE.slug}`);
    await page.getByRole("complementary", { name: "Book this service" }).getByRole("link", { name: "Book a time" }).click();
    await expect(page).toHaveURL(new RegExp(`/services/${SERVICE.slug}/book`));
    await expect(page.getByRole("heading", { name: "Pick a day and time" })).toBeVisible();

    // Pick a later day that has free slots (never today, so the provider's lead time can't
    // interfere). The two projects use different days so parallel runs never race for a slot.
    const days = page.getByRole("listbox", { name: "Dates" }).getByRole("option", { name: /has free slots/ });
    await expect(days.first()).toBeVisible();
    const dayIndex = testInfo.project.name.includes("mobile") ? 3 : 2;
    expect(await days.count()).toBeGreaterThan(dayIndex);
    const day = days.nth(dayIndex);
    await day.click();
    await expect(day).toHaveAttribute("aria-selected", "true");

    const slot = page.getByRole("radio").first();
    await expect(slot).toBeVisible();
    const slotLabel = (await slot.innerText()).trim();
    await slot.click();
    await expect(slot).toHaveAttribute("aria-checked", "true");
    await page.getByRole("button", { name: "Continue" }).click();

    await expect(page.getByRole("heading", { name: /Where, and anything they should know/ })).toBeVisible();
    await page.getByRole("textbox", { name: "Address" }).fill("House 12, Road 5, Mirpur 10, Dhaka");
    await page.getByRole("textbox", { name: "Notes for the provider" }).fill("Automated end-to-end test booking — it is cancelled straight away.");
    await page.getByRole("button", { name: "Review booking" }).click();

    await expect(page.getByRole("heading", { name: "Review and request" })).toBeVisible();
    await expect(page.getByText(slotLabel, { exact: false }).first()).toBeVisible();

    const created = page.waitForResponse((r) => /\/api\/v1\/bookings$/.test(new URL(r.url()).pathname) && r.request().method() === "POST");
    await page.getByRole("button", { name: "Request booking" }).click();
    const res = await created;
    const body = await res.json();
    expect(res.status(), JSON.stringify(body)).toBe(201);
    bookingId = body.data.id as string;
    const reference = body.data.reference as string;
    expect(body.data.status).toBe("pending");

    await expect(page.getByRole("heading", { name: `Request sent to ${SERVICE.provider}.` })).toBeVisible();
    await expect(page.getByText(reference)).toBeVisible();

    // The booking appears in the customer's list as pending… (searched by reference: the
    // list is sorted by start time, so other future demo bookings could push it off page 1)
    await page.goto(`/bookings?q=${encodeURIComponent(reference)}`);
    const row = page.getByRole("link").filter({ hasText: reference });
    await expect(row).toBeVisible();
    await expect(row).toContainText("Pending");

    // …and its page lets the customer cancel it (with a reason and a refund estimate).
    await row.click();
    await expect(page).toHaveURL(new RegExp(`/bookings/${bookingId}$`));
    await expect(page.getByRole("heading", { level: 1, name: SERVICE.title })).toBeVisible();
    await expect(page.getByText("Pending", { exact: true }).first()).toBeVisible();

    await page.getByRole("button", { name: "Cancel booking" }).click();
    const dialog = page.getByRole("dialog", { name: "Cancel booking" });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText("Refund estimate")).toBeVisible();
    await dialog.getByRole("textbox", { name: "Reason" }).fill("E2E test clean-up");
    const cancelRes = page.waitForResponse((r) => r.url().includes(`/api/v1/bookings/${bookingId}/cancel`));
    await dialog.getByRole("button", { name: "Confirm" }).click();
    expect((await cancelRes).status()).toBe(200);
    cancelled = true;

    await expect(page.getByText("Cancelled", { exact: true }).first()).toBeVisible();
    await expect(page.getByText("“E2E test clean-up”").first()).toBeVisible();
  } finally {
    // Leave the demo data as we found it even if an assertion above failed.
    if (bookingId && !cancelled) {
      const r = await apiWrite(page, "POST", `/api/v1/bookings/${bookingId}/cancel`, { reason: "E2E test clean-up" });
      if (!r.ok()) console.warn(`clean-up: cancelling booking ${bookingId} returned ${r.status()} ${await r.text()}`);
    }
  }
});
