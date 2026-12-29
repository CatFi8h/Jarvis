import { fireEvent, render, screen } from "@testing-library/react";
import { beforeAll, describe, expect, it, vi } from "vitest";
import type { Schemas } from "@/api/client";
import { setupI18n } from "@/i18n";
import { TrainCard } from "./TrainCard";

type Train = Schemas["Train"];
const base: Train = {
  number: 804,
  dep_time: "17:10",
  arr_time: "22:30",
  total_seats: 0,
  seats_known: true,
  classes: [],
  watched: false,
};

beforeAll(async () => {
  await setupI18n("en");
});

function card(train: Partial<Train>, extra: Partial<Parameters<typeof TrainCard>[0]> = {}) {
  const onWatch = vi.fn();
  const onBook = vi.fn();
  render(
    <TrainCard
      train={{ ...base, ...train }}
      bookUrl="https://gr.com.ge/b"
      onWatch={onWatch}
      onBook={onBook}
      {...extra}
    />,
  );
  return { onWatch, onBook };
}

describe("TrainCard states", () => {
  it("with seats: classes, lowest price, Book and Watch", () => {
    const { onBook, onWatch } = card({
      total_seats: 4,
      classes: [
        { name: "Economy", seats: 3, price: 35, currency: "GEL" },
        { name: "First", seats: 1, price: 70, currency: "GEL" },
      ],
    });
    expect(screen.getByText("17:10 → 22:30")).toBeInTheDocument();
    expect(screen.getByText("4 seats")).toBeInTheDocument();
    expect(screen.getByText("Economy: 3")).toBeInTheDocument();
    expect(screen.getByText("from 35 GEL")).toBeInTheDocument();
    // The label names the train to pick on gr.com.ge's list for the day.
    fireEvent.click(screen.getByRole("button", { name: "Book N804 17:10" }));
    expect(onBook).toHaveBeenCalledWith("https://gr.com.ge/b");
    fireEvent.click(screen.getByRole("button", { name: /Watch/ }));
    expect(onWatch).toHaveBeenCalled();
  });

  it("sold out: no Book, Watch is primary", () => {
    card({ total_seats: 0 });
    expect(screen.getByText("Sold out")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Book/ })).toBeNull();
    expect(screen.getByRole("button", { name: /Watch/ })).toBeEnabled();
  });

  it("schedule-only train: 'On sale soon'", () => {
    card({ seats_known: false });
    expect(screen.getByText("On sale soon")).toBeInTheDocument();
    expect(screen.queryByText("Sold out")).toBeNull();
  });

  it("already watched: badge and disabled button", () => {
    card({ watched: true });
    expect(screen.getByText("Watched")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "✓ Watching" })).toBeDisabled();
  });

  it("shows a server error inline", () => {
    card({}, { error: "Your plan allows 5 active watches." });
    expect(screen.getByRole("alert")).toHaveTextContent("Your plan allows 5 active watches.");
  });
});
