import { render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { beforeAll, describe, expect, it, vi } from "vitest";
import { setupI18n } from "@/i18n";
import { AppRoutes } from "./App";

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const me = {
  id: 1,
  telegram_id: 42,
  role: "user",
  plan: "free",
  lang: "en",
  prefs: { alerts_muted: false, heartbeat_off: false },
  quota: { max_active_watches: 5, active_watches: 1 },
};
const watch = {
  id: 5,
  provider: "gr",
  status: "active",
  muted: false,
  available: true,
  last_result: "AVAILABLE — 3 seats",
  label: "#5 Tbilisi→Batumi 2027-01-15 N804",
  created_at: "2027-01-01T00:00:00Z",
  last_alert_at: null,
  expires_on: "2027-01-15",
  params: {},
  route: "Tbilisi→Batumi",
  date: "2027-01-15",
  target: "N804",
  book_url: "https://gr.com.ge/x",
};

function renderAt(path: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[path]}>
        <AppRoutes />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeAll(async () => {
  await setupI18n("en");
  vi.stubGlobal(
    "fetch",
    vi.fn((input: Request) => {
      const url = new URL(input.url);
      if (url.pathname === "/api/v1/me") return Promise.resolve(json(me));
      if (url.pathname === "/api/v1/watches")
        return Promise.resolve(json({ items: [watch], next_cursor: null }));
      if (url.pathname === "/api/v1/watches/5") return Promise.resolve(json(watch));
      if (url.pathname === "/api/v1/watches/9")
        return Promise.resolve(json({ error: { code: "not_found", message: "watch not found" } }, 404));
      return Promise.resolve(json({ error: { code: "not_found", message: "no" } }, 404));
    }),
  );
});

describe("app shell", () => {
  it("shows the tab bar and the user's watches", async () => {
    renderAt("/watches");
    expect(await screen.findByText("Tbilisi→Batumi · Fri, Jan 15", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("Seats!")).toBeInTheDocument();
    for (const tab of ["Search", "Watches", "Alerts", "Settings"])
      expect(screen.getAllByText(tab).length).toBeGreaterThan(0);
    expect(screen.queryByText("Admin")).toBeNull(); // not an admin
  });

  it("deep-links to a watch, and 404s someone else's", async () => {
    renderAt("/watches/5");
    expect(await screen.findByText("N804")).toBeInTheDocument();
    renderAt("/watches/9");
    expect(await screen.findByText("This watch doesn't exist or isn't yours.")).toBeInTheDocument();
  });

  it("renders the login placeholder and unknown routes", async () => {
    renderAt("/login");
    expect(await screen.findByText("Sign in")).toBeInTheDocument();
    renderAt("/nope");
    expect(await screen.findByText("Page not found")).toBeInTheDocument();
  });
});
