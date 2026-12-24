import { describe, expect, it } from "vitest";
import { describeGoals, formatSeedMinutes } from "../format";

const labels = { ratio: "ratio", seed: "seeded", any: "or", all: "and" };

describe("formatSeedMinutes", () => {
  it("uses the two largest units", () => {
    expect(formatSeedMinutes(45)).toBe("45m");
    expect(formatSeedMinutes(120)).toBe("2h");
    expect(formatSeedMinutes(150)).toBe("2h 30m");
    expect(formatSeedMinutes(1440)).toBe("1d");
    expect(formatSeedMinutes(2 * 1440 + 3 * 60)).toBe("2d 3h");
  });
});

describe("describeGoals", () => {
  it("joins the goals with the condition", () => {
    expect(describeGoals({ min_ratio: 2, min_seed_minutes: 2880, condition: "any" }, labels)).toBe("ratio ≥ 2 or seeded ≥ 2d");
    expect(describeGoals({ min_ratio: 2, min_seed_minutes: 2880, condition: "all" }, labels)).toBe("ratio ≥ 2 and seeded ≥ 2d");
  });

  it("skips the goals that are not set", () => {
    expect(describeGoals({ min_ratio: 1.5, condition: "any" }, labels)).toBe("ratio ≥ 1.5");
    expect(describeGoals({ min_seed_minutes: 60, condition: "any" }, labels)).toBe("seeded ≥ 1h");
  });
});
