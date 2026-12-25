import { describe, expect, it } from "vitest";
import { addDays, formatDate, tbilisiToday } from "./format";

describe("dates in Asia/Tbilisi", () => {
  it("uses the Tbilisi calendar day", () => {
    // 21:30 UTC on Jan 10 is 01:30 on Jan 11 in Tbilisi (UTC+4).
    expect(tbilisiToday(new Date("2027-01-10T21:30:00Z"))).toBe("2027-01-11");
  });
  it("adds days across month ends", () => {
    expect(addDays("2027-01-31", 1)).toBe("2027-02-01");
  });
  it("formats per language", () => {
    expect(formatDate("2027-01-15", "en")).toMatch(/15/);
    expect(formatDate("2027-01-15", "ru")).toMatch(/янв/);
  });
});
