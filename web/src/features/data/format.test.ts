import { expect, test } from "vitest";
import {
  formatAge,
  formatDistance,
  formatDuration,
  formatPace,
  statusText,
} from "./format";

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

test("formatAge picks minutes, hours or days", () => {
  const now = Date.parse("2026-12-04T12:00:00Z");
  const ago = (ms: number) => new Date(now - ms).toISOString();
  expect(formatAge(ago(20_000), now)).toBe("just now");
  expect(formatAge(ago(7 * 60_000), now)).toBe("7 min ago");
  expect(formatAge(ago(3 * 3_600_000), now)).toBe("3 h ago");
  expect(formatAge(ago(2 * 86_400_000), now)).toBe("2 d ago");
  expect(formatAge(ago(-60_000), now)).toBe("just now");
});

test("statusText says when the retry time is unknown", () => {
  expect(statusText({ state: "throttled", retryAt: null })).toBe(
    "Throttled by Garmin",
  );
});
