import { describe, expect, it } from "vitest";
import type { Category } from "@/lib/api/types";
import { stripCategory, stripLocation, stripMaxPrice, stripPlace, stripRating, understoodChips } from "./understood";

const ac: Category = {
  id: "c1",
  parent_id: null,
  slug: "ac-repair",
  name: "AC Repair & Servicing",
  name_bn: "এসি সার্ভিসিং",
  description: "",
  icon: "snowflake",
  keywords: ["ac", "air conditioner", "not cooling", "এসি"],
  sort_order: 0,
  is_active: true,
  service_count: 3,
};

describe("understood chips: phrase stripping", () => {
  it("removes a place with its preposition", () => {
    expect(stripPlace("AC not cooling in Mirpur under 2000 taka", "Mirpur")).toBe("AC not cooling under 2000 taka");
  });
  it("removes budget phrases in several spellings", () => {
    expect(stripMaxPrice("AC not cooling under 2000 taka")).toBe("AC not cooling");
    expect(stripMaxPrice("plumber below ৳1,500 in Dhaka")).toBe("plumber in Dhaka");
    expect(stripMaxPrice("cleaning within 3000tk")).toBe("cleaning");
  });
  it("removes rating and location phrases", () => {
    expect(stripRating("electrician 4+ stars")).toBe("electrician");
    expect(stripRating("tutor rated 4.5 or more")).toBe("tutor");
    expect(stripLocation("english tutor online")).toBe("english tutor");
  });
  it("removes category keywords (longest first), including Bangla", () => {
    expect(stripCategory("my air conditioner is not cooling", ac)).toBe("my is");
    expect(stripCategory("এসি ঠিক করতে হবে", ac)).toBe("ঠিক করতে হবে");
  });
  it("builds chips only for filter keys", () => {
    const chips = understoodChips(
      { terms: ["ac"], category: "ac-repair", city: "Dhaka", area: "Mirpur", max_price_cents: 200000, language: "en" },
      [ac],
    );
    expect(chips.map((c) => c.label)).toEqual(["AC Repair & Servicing", "Area: Mirpur", "City: Dhaka", "Up to ৳2,000"]);
    const city = chips.find((c) => c.key === "city")!;
    expect(city.strip("AC in Mirpur, Dhaka")).toBe("AC");
  });
});
