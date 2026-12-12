import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Booking } from "@/lib/api/types";
import { ToastProvider } from "@/components/ui/Toast";
import { BookingActions, refundPreview } from "./BookingActions";

const base: Booking = {
  id: "b-1",
  reference: "SS-TEST01",
  customer_id: "c",
  customer_name: "Ayesha Rahman",
  provider_id: "p",
  provider_name: "TechMedic Laptop Clinic",
  service_id: "s",
  service_title: "Laptop Overheating & Cooling Fix",
  category_name: "Laptop",
  starts_at: "2026-12-20T10:00:00+06:00",
  ends_at: "2026-12-20T11:30:00+06:00",
  timezone: "Asia/Dhaka",
  status: "pending",
  price_cents: 150000,
  platform_fee_cents: 15000,
  currency: "BDT",
  customer_notes: "",
  source: "web",
  payment_status: null,
  has_review: false,
  allowed_actions: [],
  created_at: "2026-12-12T10:00:00+06:00",
};

function wrap(ui: ReactNode) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <ToastProvider>{ui}</ToastProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  document.cookie = "ss_csrf=; expires=Thu, 01 Jan 1970 00:00:00 GMT";
});

describe("<BookingActions />", () => {
  it("renders exactly the transitions listed in allowed_actions", () => {
    wrap(<BookingActions role="provider" booking={{ ...base, allowed_actions: ["accepted", "rejected"] }} />);
    expect(screen.getByRole("button", { name: /accept request/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /reject/i })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /cancel booking/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /start job/i })).not.toBeInTheDocument();
  });

  it("renders nothing when the API allows no action", () => {
    const { container } = wrap(<BookingActions role="customer" booking={{ ...base, status: "completed", allowed_actions: [] }} />);
    expect(container.querySelectorAll("button")).toHaveLength(0);
  });

  it("posts the transition with the CSRF header when clicked", async () => {
    document.cookie = "ss_csrf=csrf-abc";
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ data: { ...base, status: "accepted", allowed_actions: ["cancelled"] } }), { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);
    const onChanged = vi.fn();
    wrap(<BookingActions role="provider" booking={{ ...base, allowed_actions: ["accepted"] }} onChanged={onChanged} />);
    await userEvent.click(screen.getByRole("button", { name: /accept request/i }));
    await waitFor(() => expect(onChanged).toHaveBeenCalled());
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v1/bookings/b-1/status");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ status: "accepted" });
    expect(new Headers(init.headers).get("X-CSRF-Token")).toBe("csrf-abc");
  });

  it("asks for a reason and shows the refund estimate before cancelling", async () => {
    wrap(<BookingActions role="customer" booking={{ ...base, status: "confirmed", payment_status: "succeeded", allowed_actions: ["cancelled"] }} />);
    await userEvent.click(screen.getByRole("button", { name: /cancel booking/i }));
    expect(screen.getByText(/refund estimate/i)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^confirm$/i })).toBeDisabled();
  });
});

describe("refundPreview (published policy)", () => {
  const now = new Date("2026-12-18T10:00:00+06:00");
  it("is 0% when nothing was paid", () => {
    expect(refundPreview({ ...base, status: "accepted" }, "customer", now).percent).toBe(0);
  });
  it("is 100% at least 24 h before start", () => {
    expect(refundPreview({ ...base, status: "confirmed", payment_status: "succeeded" }, "customer", now).percent).toBe(100);
  });
  it("is 50% inside 24 h", () => {
    const soon = new Date("2026-12-20T00:00:00+06:00");
    expect(refundPreview({ ...base, status: "confirmed", payment_status: "succeeded" }, "customer", soon).percent).toBe(50);
  });
  it("is 100% when the provider cancels", () => {
    const soon = new Date("2026-12-20T09:00:00+06:00");
    expect(refundPreview({ ...base, status: "confirmed", payment_status: "succeeded" }, "provider", soon).percent).toBe(100);
  });
});
