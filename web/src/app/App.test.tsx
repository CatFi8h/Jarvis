import { screen } from "@testing-library/react";
import { beforeAll, beforeEach, describe, expect, it } from "vitest";
import { setupI18n } from "@/i18n";
import { fixtures, json, mockApi, renderWith } from "@/test/utils";
import { AppRoutes } from "./App";

beforeAll(async () => {
  await setupI18n("en");
});

beforeEach(() => {
  mockApi({
    "/api/v1/me": () => json(fixtures.me),
    "/api/v1/meta": () =>
      json({
        directions: [
          { token: "tb", from: "Tbilisi", to: "Batumi" },
          { token: "bt", from: "Batumi", to: "Tbilisi" },
        ],
        min_date: "2027-01-01",
        max_date: "2027-02-10",
        providers: ["gr"],
        app_url: "",
        bot_username: "jarvis_bot",
      }),
    "/api/v1/watches": () => json({ items: [fixtures.watch], next_cursor: null }),
    "/api/v1/watches/5": () => json(fixtures.watch),
    "/api/v1/watches/5/history": () => json(fixtures.history),
    "/api/v1/watches/9": () => json({ error: { code: "not_found", message: "watch not found" } }, 404),
  });
});

describe("app shell", () => {
  it("lists watches grouped by date with the quota and tab bar", async () => {
    renderWith(<AppRoutes />, "/watches");
    // (The mock answers the active and the expired list with the same watch.)
    expect((await screen.findAllByText("Tbilisi→Batumi")).length).toBeGreaterThan(0);
    expect(await screen.findByText("Expired (1)")).toBeInTheDocument();
    expect(await screen.findByText("1 / 5 watches")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /Jan 15/ })).toBeInTheDocument();
    for (const tab of ["Search", "Watches", "Alerts", "Settings"])
      expect(screen.getAllByText(tab).length).toBeGreaterThan(0);
    expect(screen.queryByText("Admin")).toBeNull();
  });

  it("deep-links to a watch; someone else's is not found", async () => {
    renderWith(<AppRoutes />, "/watches/5");
    expect(await screen.findByRole("heading", { level: 1, name: "Tbilisi→Batumi" })).toBeInTheDocument();
    renderWith(<AppRoutes />, "/watches/9");
    expect(await screen.findByText("This watch doesn't exist or isn't yours.")).toBeInTheDocument();
  });

  it("login landing shows the hero and 'Open in Telegram'", async () => {
    renderWith(<AppRoutes />, "/login");
    expect(await screen.findByText("Never miss a train seat")).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: /Open in Telegram/ })).toHaveAttribute(
      "href",
      "https://t.me/jarvis_bot",
    );
  });

  it("login shows the callback's error", async () => {
    renderWith(<AppRoutes />, "/login?error=account_banned");
    expect(await screen.findByRole("alert")).toHaveTextContent("This account is banned.");
  });

  it("search offers both directions and a swap button", async () => {
    renderWith(<AppRoutes />, "/");
    expect(await screen.findByRole("button", { name: "Swap direction" })).toBeInTheDocument();
    expect(screen.getByText("Tbilisi")).toBeInTheDocument();
  });
});
