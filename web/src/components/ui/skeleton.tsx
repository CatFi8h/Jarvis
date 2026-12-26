import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

export function Skeleton({ className, ...props }: ComponentProps<"div">) {
  return <div aria-hidden className={cn("animate-pulse rounded-md bg-muted", className)} {...props} />;
}

/** CardSkeletons is the loading state for card lists. */
export function CardSkeletons({ count = 3 }: { count?: number }) {
  return (
    <div className="space-y-3" role="status" aria-live="polite">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="space-y-2 rounded-lg bg-card p-4">
          <Skeleton className="h-4 w-2/3" />
          <Skeleton className="h-3 w-1/3" />
          <Skeleton className="h-8 w-full" />
        </div>
      ))}
    </div>
  );
}
