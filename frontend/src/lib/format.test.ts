import { describe, expect, it } from "vitest";
import {
  addDaysKey,
  dateKeyInTz,
  formatDate,
  formatDuration,
  formatMoney,
  formatMoneyCompact,
  formatPrice,
  formatTime,
  formatTimeRange,
  takaToCents,
  tzLabel,
  weekdayOfKey,
} from "./format";

describe("money (integer poisha)", () => {
  it("formats whole taka with grouping and the ৳ symbol", () => {
    expect(formatMoney(150000)).toBe("৳1,500");
    expect(formatMoney(0)).toBe("৳0");
    expect(formatMoney(7300000)).toBe("৳73,000");
  });
  it("keeps poisha when present and handles negatives", () => {
    expect(formatMoney(150050)).toBe("৳1,500.50");
    expect(formatMoney(-15000)).toBe("−৳150");
  });
  it("renders a dash for missing values", () => {
    expect(formatMoney(null)).toBe("—");
    expect(formatMoney(undefined)).toBe("—");
  });
  it("formats price types", () => {
    expect(formatPrice(100000, "fixed")).toBe("৳1,000");
    expect(formatPrice(100000, "starting_at")).toBe("from ৳1,000");
    expect(formatPrice(80000, "hourly")).toBe("৳800 / hr");
  });
  it("converts typed taka to poisha without float drift", () => {
    expect(takaToCents("1,500")).toBe(150000);
    expect(takaToCents("19.99")).toBe(1999);
    expect(takaToCents(0.1 + 0.2)).toBe(30);
  });
  it("compacts for chart axes", () => {
    expect(formatMoneyCompact(1_250_000)).toBe("৳12.5k");
    expect(formatMoneyCompact(15_000_000)).toBe("৳1.5L");
  });
});

describe("time in the provider's timezone", () => {
  const iso = "2026-12-15T10:00:00+06:00";
  it("shows Dhaka wall-clock time regardless of the input offset", () => {
    expect(formatTime(iso, "Asia/Dhaka")).toBe("10:00 AM");
    expect(formatTime("2026-12-15T04:00:00Z", "Asia/Dhaka")).toBe("10:00 AM");
    expect(formatTimeRange(iso, "2026-12-15T11:30:00+06:00", "Asia/Dhaka")).toBe("10:00 AM – 11:30 AM");
  });
  it("formats the date in the zone (crossing UTC midnight)", () => {
    expect(formatDate("2026-12-14T19:30:00Z", "Asia/Dhaka")).toBe("Tue, 15 Dec 2026");
    expect(dateKeyInTz("2026-12-14T19:30:00Z", "Asia/Dhaka")).toBe("2026-12-15");
  });
  it("labels the zone with its offset", () => {
    expect(tzLabel("Asia/Dhaka")).toBe("Dhaka time (GMT+6)");
  });
  it("does calendar arithmetic on date keys", () => {
    expect(addDaysKey("2026-12-31", 1)).toBe("2027-01-01");
    expect(addDaysKey("2026-03-01", -1)).toBe("2026-02-28");
    expect(weekdayOfKey("2026-12-13")).toBe(0); // Sunday
  });
  it("formats durations", () => {
    expect(formatDuration(90)).toBe("1 h 30 min");
    expect(formatDuration(45)).toBe("45 min");
    expect(formatDuration(120)).toBe("2 h");
  });
});
