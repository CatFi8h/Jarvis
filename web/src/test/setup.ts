import "@testing-library/jest-dom/vitest";
import { cleanup, configure } from "@testing-library/react";
import { afterEach } from "vitest";

afterEach(() => cleanup());
// Lazy chunks (admin, ECharts) load slower when the whole suite runs in parallel.
configure({ asyncUtilTimeout: 4000 });

// jsdom lacks these; components use them.
class RO {
  observe() {}
  unobserve() {}
  disconnect() {}
}
const g = globalThis as { ResizeObserver?: unknown };
g.ResizeObserver ??= RO;
const w = window as { matchMedia?: unknown };
w.matchMedia ??= (q: string) => ({
  matches: false,
  media: q,
  onchange: null,
  addEventListener: () => undefined,
  removeEventListener: () => undefined,
  addListener: () => undefined,
  removeListener: () => undefined,
  dispatchEvent: () => false,
});
