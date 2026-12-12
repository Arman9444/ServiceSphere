"use client";

import { useEffect, useState } from "react";
import type { Booking } from "@/lib/api/types";

/** Debounces a fast-changing value (search boxes). */
export function useDebounced<T>(value: T, delay = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), delay);
    return () => clearTimeout(t);
  }, [value, delay]);
  return v;
}

export type BookingTab = "all" | "upcoming" | "completed" | "cancelled" | "disputed";

/** Tab → `status` query (comma-separated list understood by GET /bookings). */
export const TAB_STATUS: Record<BookingTab, string> = {
  all: "",
  upcoming: "pending,accepted,confirmed,in_progress",
  completed: "completed",
  cancelled: "cancelled,rejected,expired",
  disputed: "disputed",
};

export const BOOKING_TABS: { value: BookingTab; label: string }[] = [
  { value: "all", label: "All" },
  { value: "upcoming", label: "Upcoming" },
  { value: "completed", label: "Completed" },
  { value: "cancelled", label: "Cancelled" },
  { value: "disputed", label: "Disputed" },
];

export function isBookingTab(v: string | null): v is BookingTab {
  return v !== null && v in TAB_STATUS;
}

/** True when the customer still owes payment for an accepted booking. */
export function awaitingPayment(b: Booking): boolean {
  return b.status === "accepted" && b.payment_status !== "succeeded" && b.payment_status !== "processing";
}

const BN = /[ঀ-৿]/;
/** Language attribute for user/assistant text (Bangla script → "bn"). */
export function langOf(text: string): "bn" | "en" {
  return BN.test(text) ? "bn" : "en";
}

export function greeting(now = new Date(), tz = "Asia/Dhaka"): string {
  const h = Number(new Intl.DateTimeFormat("en-GB", { hour: "2-digit", hour12: false, timeZone: tz }).format(now));
  if (h < 5) return "Good evening";
  if (h < 12) return "Good morning";
  if (h < 17) return "Good afternoon";
  return "Good evening";
}
