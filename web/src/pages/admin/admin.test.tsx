import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeAll, describe, expect, it } from "vitest";
import { AppRoutes } from "@/app/App";
import { setupI18n } from "@/i18n";
import { fixtures, json, mockApi, renderWith } from "@/test/utils";
import { parseDuration } from "./SettingsPage";

const admin = { ...fixtures.me, id: 1, role: "admin" };
const stats = {
  users: { total: 10, new_7d: 2, dau: 3 },
  kpis: {
    users: { value: 10, prev: 8 },
    new_7d: { value: 2, prev: 4 },
    dau: { value: 3, prev: 3 },
    active_watches: { value: 7, prev: null },
    alerts_today: { value: 5, prev: 0 },
  },
  active_watches: { gr: 7 },
  alerts_per_day: [{ day: "2027-01-01", count: 4 }],
  polls_per_hour: [
    {
      hour: "2027-01-01T10:00:00Z",
      provider: "gr",
      total: 60,
      ok: 57,
      success_rate: 0.95,
      p50_ms: 300,
      p95_ms: 900,
    },
  ],
  providers: [
    {
      name: "gr",
      breaker: "open",
      open_until: "2027-01-01T10:05:00Z",
      polls: 9,
      failures: 5,
      last_poll: null,
      last_ok: "2027-01-01T09:00:00Z",
      polls_1h: 60,
      failed_1h: 3,
      error_rate_1h: 0.05,
    },
  ],
  app: { version: "1.4.0", commit: "abcdef1234", started_at: "2027-01-01T00:00:00Z", uptime_s: 60 },
  top_targets: [
    {
      provider: "gr",
      target_key: "56014-57151-2027-01-15",
      label: "Tbilisi→Batumi",
      date: "2027-01-15",
      count: 4,
    },
  ],
};
const user = {
  id: 7,
  telegram_id: 777,
  username: "ann",
  first_name: "Ann",
  lang: "ru",
  role: "user",
  plan: "free",
  banned_at: null,
  blocked_bot_at: null,
  created_at: "2027-01-01T00:00:00Z",
  last_seen_at: null,
  active_watches: 1,
};
const setting = (
  key: string,
  type: string,
  value: unknown,
  def: unknown,
  min: unknown,
  max: unknown = null,
) => ({
  key,
  type,
  value,
  default: def,
  min,
  max,
  zero_off: key === "heartbeat_every",
  updated_at: null,
  updated_by: null,
});
const settings = {
  items: [
    setting("gr.check_interval", "duration", "60s", "60s", "1m"),
    setting("quota.free.max_active_watches", "integer", 5, 5, 1, 1000),
  ],
};

beforeAll(async () => {
  await setupI18n("en");
});

function api(extra: Record<string, (b: unknown) => Response> = {}) {
  return mockApi({
    "/api/v1/me": () => json(admin),
    "/api/v1/meta": () =>
      json({ directions: [], min_date: "", max_date: "", providers: ["gr"], app_url: "", bot_username: "" }),
    "/api/v1/admin/stats": () => json(stats),
    "/api/v1/admin/users": () => json({ items: [user], next_cursor: "7" }),
    "/api/v1/admin/watches": () =>
      json({ items: [{ ...fixtures.watch, telegram_id: 777 }], next_cursor: null }),
    "/api/v1/admin/users/7/notifications": () => json({ items: [], next_cursor: null }),
    "PATCH /api/v1/admin/users/7": (b) =>
      json({ ...user, banned_at: (b as { banned?: boolean }).banned ? "2027-01-02T00:00:00Z" : null }),
    "POST /api/v1/admin/watches/cancel": (b) => json({ cancelled: (b as { ids: number[] }).ids }),
    "GET /api/v1/admin/settings": () => json(settings),
    "PUT /api/v1/admin/settings": () => json(settings),
    "POST /api/v1/admin/broadcast": (b) =>
      json({ recipients: 9, queued: !(b as { dry_run?: boolean }).dry_run }),
    ...extra,
  });
}

describe("admin panel", () => {
  it("is hidden from non-admins", async () => {
    mockApi({
      "/api/v1/me": () => json(fixtures.me),
      "/api/v1/watches": () => json({ items: [], next_cursor: null }),
    });
    renderWith(<AppRoutes />, "/admin/users");
    // Redirected home: no admin heading, no Admin tab.
    await waitFor(() => expect(screen.queryByRole("heading", { name: "Users" })).toBeNull());
    expect(screen.queryByText("Admin")).toBeNull();
  });

  it("dashboard: KPI deltas, breaker banner, provider card", async () => {
    api();
    renderWith(<AppRoutes />, "/admin");
    expect(await screen.findByRole("alert")).toHaveTextContent("circuit breaker open for gr");
    const kpis = screen.getByRole("region", { name: "Key numbers" });
    expect(within(kpis).getByText("+2 (+25%) vs last week")).toBeInTheDocument(); // users 10 vs 8
    expect(within(kpis).getByText("-2 (-50%) vs last week")).toBeInTheDocument(); // new 2 vs 4
    expect(within(kpis).getByText("no history yet")).toBeInTheDocument(); // active watches
    expect(screen.getByTestId("provider-gr")).toHaveTextContent("Breaker open");
    expect(screen.getByTestId("provider-gr")).toHaveTextContent("5.0% (3/60)");
    expect(screen.getAllByText("Admin").length).toBeGreaterThan(0); // nav visible to admins
    expect(screen.getByText(/Version 1\.4\.0 \(abcdef1\)/)).toBeInTheDocument();
  });

  it("users: drawer, ban only after confirm, load more uses the cursor", async () => {
    const calls = api();
    renderWith(<AppRoutes />, "/admin/users");
    fireEvent.click(await screen.findByText("@ann"));
    const drawer = await screen.findByRole("dialog", { name: "@ann" });
    fireEvent.change(within(drawer).getByLabelText("Reason (optional)"), { target: { value: "spam" } });
    fireEvent.click(within(drawer).getByRole("button", { name: "Ban" }));
    expect(calls.some((c) => c.method === "PATCH")).toBe(false);
    fireEvent.click(screen.getAllByRole("button", { name: "Ban" }).at(-1) as HTMLElement);
    await waitFor(() =>
      expect(calls).toContainEqual({
        method: "PATCH",
        path: "/api/v1/admin/users/7",
        body: { banned: true, reason: "spam" },
      }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    await waitFor(() => expect(calls.filter((c) => c.path === "/api/v1/admin/users")).toHaveLength(2));
  });

  it("watches: bulk cancel selected after confirm", async () => {
    const calls = api();
    renderWith(<AppRoutes />, "/admin/watches");
    fireEvent.click(await screen.findByLabelText("Select watch 5"));
    expect(screen.getByText("Selected: 1")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Cancel selected" }));
    fireEvent.click(screen.getAllByRole("button", { name: "Cancel selected" }).at(-1) as HTMLElement);
    await waitFor(() =>
      expect(calls).toContainEqual({
        method: "POST",
        path: "/api/v1/admin/watches/cancel",
        body: { ids: [5] },
      }),
    );
  });

  it("settings: validates before saving and sends typed values", async () => {
    const calls = api();
    renderWith(<AppRoutes />, "/admin/settings");
    const interval = await screen.findByLabelText("gr.check_interval");
    fireEvent.change(interval, { target: { value: "10s" } });
    expect(screen.getByText("Must be at least 1m.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save changes (1)" })).toBeDisabled();
    fireEvent.change(interval, { target: { value: "90s" } });
    fireEvent.change(screen.getByLabelText("quota.free.max_active_watches"), { target: { value: "7" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes (2)" }));
    await waitFor(() =>
      expect(calls).toContainEqual({
        method: "PUT",
        path: "/api/v1/admin/settings",
        body: { "gr.check_interval": "90s", "quota.free.max_active_watches": 7 },
      }),
    );
  });

  it("broadcast: preview counts recipients, send needs confirm", async () => {
    const calls = api();
    renderWith(<AppRoutes />, "/admin/broadcast");
    fireEvent.change(await screen.findByLabelText("Message"), { target: { value: "Maintenance tonight" } });
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled(); // preview first
    fireEvent.click(screen.getByRole("button", { name: "Preview" }));
    expect(await screen.findByText("Will reach 9 users:")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(calls.filter((c) => c.path === "/api/v1/admin/broadcast")).toHaveLength(1);
    fireEvent.click(screen.getAllByRole("button", { name: "Send" }).at(-1) as HTMLElement);
    await waitFor(() =>
      expect(calls).toContainEqual({
        method: "POST",
        path: "/api/v1/admin/broadcast",
        body: { text: "Maintenance tonight", lang: "" },
      }),
    );
  });

  it("parses Go durations", () => {
    expect(parseDuration("90s")).toBe(90_000);
    expect(parseDuration("1h30m")).toBe(5_400_000);
    expect(parseDuration("0s")).toBe(0);
    expect(parseDuration("10")).toBeNull();
    expect(parseDuration("fast")).toBeNull();
  });
});
