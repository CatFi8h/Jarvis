import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";
import { MemoryRouter } from "react-router";
import { vi } from "vitest";
import { ToastProvider } from "@/components/ui/toast";

export const json = (body: unknown, status = 200) =>
  new Response(status === 204 ? null : JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

export interface Call {
  method: string;
  path: string;
  body: unknown;
}

/** mockApi stubs fetch with route → response and records calls. */
export function mockApi(routes: Record<string, (body: unknown) => Response>) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (req: Request) => {
      const url = new URL(req.url);
      const body: unknown = req.body
        ? await req
            .clone()
            .json()
            .catch(() => null)
        : null;
      calls.push({ method: req.method, path: url.pathname, body });
      const key = `${req.method} ${url.pathname}`;
      const h = routes[key] ?? routes[url.pathname];
      return h ? h(body) : json({ error: { code: "not_found", message: `no mock for ${key}` } }, 404);
    }),
  );
  return calls;
}

export function renderWith(ui: ReactNode, path = "/") {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <ToastProvider>
        <MemoryRouter initialEntries={[path]}>{ui}</MemoryRouter>
      </ToastProvider>
    </QueryClientProvider>,
  );
}

export const fixtures = {
  me: {
    id: 1,
    telegram_id: 42,
    first_name: "Ann",
    role: "user",
    plan: "free",
    lang: "en",
    prefs: { alerts_muted: false, heartbeat_off: false },
    quota: { max_active_watches: 5, active_watches: 1 },
  },
  watch: {
    id: 5,
    provider: "gr",
    status: "active",
    muted: false,
    available: true,
    last_result: "AVAILABLE — 3 seats (Economy: 3 @ 35 GEL)",
    label: "#5 Tbilisi→Batumi 2027-01-15 N804",
    created_at: "2027-01-01T00:00:00Z",
    last_alert_at: null,
    last_checked_at: new Date(Date.now() - 120_000).toISOString(),
    expires_on: "2027-01-15",
    params: {},
    route: "Tbilisi→Batumi",
    dir: "tb",
    date: "2027-01-15",
    target: "N804",
    train_number: "804",
    book_url: "https://gr.com.ge/x",
  },
  history: {
    watch_id: 5,
    from: "2027-01-01T00:00:00Z",
    to: "2027-01-02T00:00:00Z",
    last_polled_at: "2027-01-02T00:00:00Z",
    alerts: ["2027-01-01T12:00:00Z"],
    series: [
      {
        class: "Economy",
        points: [
          { t: "2027-01-01T06:00:00Z", free: 0, price: 35 },
          { t: "2027-01-01T12:00:00Z", free: 3, price: 35 },
        ],
      },
      { class: "First", points: [{ t: "2027-01-01T06:00:00Z", free: 1, price: 60 }] },
    ],
  },
};
