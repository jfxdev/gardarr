import { describe, expect, it } from "vitest";
import { expirationBounds, toExpiresOn, MAX_TOKEN_LIFETIME_DAYS } from "../expiration";

describe("expirationBounds", () => {
  it("allows tomorrow up to one year ahead and defaults to one year ahead", () => {
    const now = new Date(2026, 11, 12, 15, 30);
    const { min, max, defaultDate } = expirationBounds(now);

    expect(toExpiresOn(min)).toBe("2026-12-13");
    expect(toExpiresOn(max)).toBe("2027-12-12");
    expect(defaultDate).toEqual(max);
    expect(MAX_TOKEN_LIFETIME_DAYS).toBe(365);
  });

  it("never exceeds 365 days across a leap day", () => {
    const { max } = expirationBounds(new Date(2027, 5, 1));
    expect(toExpiresOn(max)).toBe("2028-05-31");
  });
});
