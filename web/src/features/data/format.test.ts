import { expect, test } from "vitest";
import { formatDistance, formatDuration, formatPace } from "./format";

test("formatDistance shows km with 2 decimals", () => {
  expect(formatDistance(5000)).toBe("5.00 km");
  expect(formatDistance(1234)).toBe("1.23 km");
});

test("formatDuration shows m:ss, or h:mm:ss from an hour", () => {
  expect(formatDuration(59.6)).toBe("1:00");
  expect(formatDuration(1500)).toBe("25:00");
  expect(formatDuration(3725)).toBe("1:02:05");
});

test("formatPace shows min:ss per km, or a dash without distance", () => {
  expect(formatPace(1000, 300)).toBe("5:00 /km");
  expect(formatPace(500, 160)).toBe("5:20 /km");
  expect(formatPace(0, 160)).toBe("–");
});
