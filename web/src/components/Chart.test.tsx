import { render, screen } from "@testing-library/react";
import { beforeAll, describe, expect, it } from "vitest";
import { setupI18n } from "@/i18n";
import { HistoryChart } from "@/features/watches/HistoryChart";
import { fixtures } from "@/test/utils";

beforeAll(async () => {
  await setupI18n("en");
});

describe("chart wrapper", () => {
  it("lazy-loads ECharts and renders the history fixture with an accessible name and summary", async () => {
    render(<HistoryChart history={fixtures.history as never} />);
    const chart = await screen.findByRole("img", { name: "Free seats over time" }, { timeout: 5000 });
    // A text summary for screen readers.
    expect(
      screen.getByText(/Latest free seats per class: Economy: 3, First: 1\. 1 alerts sent/),
    ).toBeInTheDocument();
    // ECharts drew into the container (SVG renderer).
    await new Promise((r) => setTimeout(r, 50));
    expect(chart.querySelector("svg")).not.toBeNull();
  });
});
