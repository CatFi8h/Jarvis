import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

export function Badge({ className, ...props }: ComponentProps<"span">) {
  return (
    <span
      className={cn("rounded-full bg-success px-2 py-0.5 text-xs font-semibold text-white", className)}
      {...props}
    />
  );
}
