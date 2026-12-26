import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

export type Tone = "ok" | "warn" | "bad" | "info" | "muted";

const tones: Record<Tone, string> = {
  ok: "bg-success/15 text-success",
  warn: "bg-warning/20 text-warning-foreground",
  bad: "bg-destructive/15 text-destructive",
  info: "bg-primary/15 text-primary",
  muted: "bg-muted text-muted-foreground",
};

/** Pill is a small status/label chip with a semantic tone. */
export function Pill({ tone = "muted", className, ...props }: ComponentProps<"span"> & { tone?: Tone }) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium",
        tones[tone],
        className,
      )}
      {...props}
    />
  );
}

/** seatTone colours a seat count: many → ok, few (1–4) → warn, none → bad. */
export function seatTone(free: number | null | undefined): Tone {
  if (free == null) return "muted";
  if (free <= 0) return "bad";
  if (free < 5) return "warn";
  return "ok";
}
