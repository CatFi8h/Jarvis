import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeAll, beforeEach, describe, expect, it } from "vitest";
import { setupI18n } from "@/i18n";
import { fixtures, json, mockApi, renderWith, type Call } from "@/test/utils";
import { statusOf, totals, WatchCard } from "./WatchCard";

let calls: Call[];

beforeAll(async () => {
  await setupI18n("en");
});

beforeEach(() => {
  calls = mockApi({
    "GET /api/v1/watches/5/history": () => json(fixtures.history),
    "PATCH /api/v1/watches/5": (b) => json({ ...fixtures.watch, ...(b as object) }),
    "POST /api/v1/watches/5/check": () => json(fixtures.watch),
    "DELETE /api/v1/watches/5": () => json(null, 204),
  });
});

describe("WatchCard", () => {
  it("shows status, result, last checked and Book", async () => {
    renderWith(<WatchCard w={fixtures.watch as never} />);
    expect(screen.getByText("Seats available")).toBeInTheDocument();
    expect(screen.getByText(/AVAILABLE — 3 seats/)).toBeInTheDocument();
    expect(screen.getByText(/Checked 2 min\. ago/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Book N804" })).toBeInTheDocument();
    expect(await screen.findByRole("img", { name: "Free seats over time" })).toBeInTheDocument(); // sparkline
  });

  it("actions call the API: check, pause, mute, delete (after confirm)", async () => {
    renderWith(<WatchCard w={fixtures.watch as never} />);
    fireEvent.click(screen.getByRole("button", { name: /Check now/ }));
    fireEvent.click(screen.getByRole("button", { name: "Pause" }));
    fireEvent.click(screen.getByRole("button", { name: "Mute alerts" }));
    await waitFor(() => expect(calls.filter((c) => c.method !== "GET")).toHaveLength(3));
    expect(calls).toContainEqual({ method: "POST", path: "/api/v1/watches/5/check", body: null });
    expect(calls).toContainEqual({ method: "PATCH", path: "/api/v1/watches/5", body: { paused: true } });
    expect(calls).toContainEqual({ method: "PATCH", path: "/api/v1/watches/5", body: { muted: true } });

    fireEvent.click(screen.getByRole("button", { name: "Stop" })); // opens the confirm dialog
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    fireEvent.click(screen.getAllByText("Stop").at(-1) as HTMLElement); // confirm
    await waitFor(() =>
      expect(calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/watches/5")).toBe(true),
    );
  });

  it("status pill and sparkline totals", () => {
    expect(statusOf({ ...fixtures.watch, status: "paused" } as never).key).toBe("watches.status.paused");
    expect(statusOf({ ...fixtures.watch, available: false } as never).key).toBe("watches.status.watching");
    expect(statusOf({ ...fixtures.watch, status: "expired" } as never).key).toBe("watches.status.expired");
    // Economy 0, First 1 → 0+1; Economy 3 → 3+1
    expect(totals(fixtures.history.series)).toEqual([0, 1, 4]);
  });
});
