// TanStack Query hooks over the typed client.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { client, unwrap, type Schemas } from "./client";

export const keys = {
  me: ["me"] as const,
  meta: ["meta"] as const,
  watches: (status: string) => ["watches", status] as const,
  watch: (id: number) => ["watch", id] as const,
  trains: (dir: string, date: string) => ["trains", dir, date] as const,
  notifications: ["notifications"] as const,
};

export function useMe() {
  return useQuery({ queryKey: keys.me, queryFn: async () => unwrap(await client.GET("/me")), retry: false });
}

export function useMeta() {
  return useQuery({
    queryKey: keys.meta,
    queryFn: async () => unwrap(await client.GET("/meta")),
    staleTime: 10 * 60_000,
  });
}

type WatchStatus = "active" | "paused" | "expired" | "cancelled" | "all";

export function useWatches(status: WatchStatus = "active") {
  return useQuery({
    queryKey: keys.watches(status),
    queryFn: async () => unwrap(await client.GET("/watches", { params: { query: { status, limit: 100 } } })),
  });
}

export function useWatch(id: number) {
  return useQuery({
    queryKey: keys.watch(id),
    queryFn: async () => unwrap(await client.GET("/watches/{id}", { params: { path: { id } } })),
  });
}

export function useTrains(dir: string | undefined, date: string | undefined) {
  return useQuery({
    queryKey: keys.trains(dir ?? "", date ?? ""),
    enabled: !!dir && !!date,
    queryFn: async () =>
      unwrap(
        await client.GET("/trains", {
          params: { query: { dir: dir as "tb" | "bt", date: date ?? "" } },
        }),
      ),
  });
}

export function useNotifications() {
  return useQuery({
    queryKey: keys.notifications,
    queryFn: async () => unwrap(await client.GET("/notifications", { params: { query: { limit: 50 } } })),
  });
}

function useInvalidateWatches() {
  const qc = useQueryClient();
  return () =>
    qc.invalidateQueries({ predicate: (q) => q.queryKey[0] === "watches" || q.queryKey[0] === "trains" });
}

export function useCreateWatch() {
  const invalidate = useInvalidateWatches();
  return useMutation({
    mutationFn: async (body: Schemas["WatchCreate"]) => unwrap(await client.POST("/watches", { body })),
    onSuccess: invalidate,
  });
}

export function useCheckWatch() {
  const invalidate = useInvalidateWatches();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(await client.POST("/watches/{id}/check", { params: { path: { id } } })),
    onSuccess: invalidate,
  });
}

export function useDeleteWatch() {
  const invalidate = useInvalidateWatches();
  return useMutation({
    mutationFn: async (id: number) => {
      const res = await client.DELETE("/watches/{id}", { params: { path: { id } } });
      if (!res.response.ok) unwrap(res);
    },
    onSuccess: invalidate,
  });
}

export function usePatchMe() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: Schemas["MePatch"]) => unwrap(await client.PATCH("/me", { body })),
    onSuccess: (me) => qc.setQueryData(keys.me, me),
  });
}
