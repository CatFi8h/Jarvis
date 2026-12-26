// TanStack Query hooks over the typed client.
import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { client, unwrap, type Schemas } from "./client";

type Watch = Schemas["Watch"];
type WatchPage = Schemas["WatchPage"];

export const keys = {
  me: ["me"] as const,
  meta: ["meta"] as const,
  watches: (status: string) => ["watches", status] as const,
  watch: (id: number) => ["watch", id] as const,
  history: (id: number) => ["history", id] as const,
  trains: (dir: string, date: string) => ["trains", dir, date] as const,
  availability: (dir: string, from: string, to: string) => ["availability", dir, from, to] as const,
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

/** WatchStatus "" = the API default (active + paused). */
type WatchStatus = "" | "active" | "paused" | "expired" | "cancelled" | "all";

export function useWatches(status: WatchStatus = "") {
  return useQuery({
    queryKey: keys.watches(status),
    queryFn: async () =>
      unwrap(
        await client.GET("/watches", { params: { query: { ...(status ? { status } : {}), limit: 100 } } }),
      ),
    refetchInterval: 60_000, // only while the page is visible (TanStack default)
  });
}

export function useWatch(id: number) {
  return useQuery({
    queryKey: keys.watch(id),
    queryFn: async () => unwrap(await client.GET("/watches/{id}", { params: { path: { id } } })),
    refetchInterval: 60_000,
  });
}

export function useHistory(id: number, enabled = true) {
  return useQuery({
    queryKey: keys.history(id),
    enabled,
    queryFn: async () => unwrap(await client.GET("/watches/{id}/history", { params: { path: { id } } })),
    staleTime: 60_000,
  });
}

export function useTrains(dir: string | undefined, date: string | undefined) {
  return useQuery({
    queryKey: keys.trains(dir ?? "", date ?? ""),
    enabled: !!dir && !!date,
    staleTime: 30_000,
    queryFn: async () =>
      unwrap(
        await client.GET("/trains", { params: { query: { dir: dir as "tb" | "bt", date: date ?? "" } } }),
      ),
  });
}

export function useAvailability(dir: "tb" | "bt", from: string, to: string) {
  return useQuery({
    queryKey: keys.availability(dir, from, to),
    staleTime: 60_000,
    queryFn: async () => unwrap(await client.GET("/availability", { params: { query: { dir, from, to } } })),
  });
}

export function useNotifications() {
  return useQuery({
    queryKey: keys.notifications,
    queryFn: async () => unwrap(await client.GET("/notifications", { params: { query: { limit: 50 } } })),
  });
}

function invalidateWatches(qc: QueryClient) {
  return qc.invalidateQueries({
    predicate: (q) => ["watches", "watch", "trains", "me", "history"].includes(String(q.queryKey[0])),
  });
}

export function useCreateWatch() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: Schemas["WatchCreate"]) => unwrap(await client.POST("/watches", { body })),
    onSuccess: () => invalidateWatches(qc),
  });
}

export function useCheckWatch() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) =>
      unwrap(await client.POST("/watches/{id}/check", { params: { path: { id } } })),
    onSuccess: (w) => {
      qc.setQueryData(keys.watch(w.id), w);
      void invalidateWatches(qc);
    },
  });
}

/** optimistic applies fn to every cached watch list and the single watch, and
 *  returns a rollback. */
function optimistic(qc: QueryClient, id: number, fn: (w: Watch) => Watch | null) {
  const lists = qc.getQueriesData<WatchPage>({ queryKey: ["watches"] });
  const single = qc.getQueryData<Watch>(keys.watch(id));
  for (const [key, page] of lists) {
    if (!page) continue;
    const items = page.items.flatMap((w) => (w.id === id ? (fn(w) ?? []) : [w]));
    qc.setQueryData<WatchPage>(key, { ...page, items });
  }
  if (single) {
    const next = fn(single);
    if (next) qc.setQueryData(keys.watch(id), next);
  }
  return () => {
    for (const [key, page] of lists) qc.setQueryData(key, page);
    if (single) qc.setQueryData(keys.watch(id), single);
  };
}

export function usePatchWatch() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, patch }: { id: number; patch: Schemas["WatchPatch"] }) =>
      unwrap(await client.PATCH("/watches/{id}", { params: { path: { id } }, body: patch })),
    onMutate: async ({ id, patch }) => {
      await qc.cancelQueries({ queryKey: ["watches"] });
      return optimistic(qc, id, (w) => ({
        ...w,
        ...(patch.muted !== undefined ? { muted: patch.muted } : {}),
        ...(patch.paused !== undefined ? { status: patch.paused ? "paused" : "active" } : {}),
      }));
    },
    onError: (_e, _v, rollback) => rollback?.(),
    onSettled: () => invalidateWatches(qc),
  });
}

export function useDeleteWatch() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      const res = await client.DELETE("/watches/{id}", { params: { path: { id } } });
      if (!res.response.ok) unwrap(res);
    },
    onMutate: async (id) => {
      await qc.cancelQueries({ queryKey: ["watches"] });
      return optimistic(qc, id, () => null);
    },
    onError: (_e, _v, rollback) => rollback?.(),
    onSettled: () => invalidateWatches(qc),
  });
}

export function usePatchMe() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: Schemas["MePatch"]) => unwrap(await client.PATCH("/me", { body })),
    onMutate: async (body) => {
      await qc.cancelQueries({ queryKey: keys.me });
      const prev = qc.getQueryData<Schemas["Me"]>(keys.me);
      if (prev) {
        qc.setQueryData<Schemas["Me"]>(keys.me, {
          ...prev,
          ...(body.lang ? { lang: body.lang } : {}),
          prefs: {
            alerts_muted: body.alerts_muted ?? prev.prefs.alerts_muted,
            heartbeat_off: body.heartbeat_off ?? prev.prefs.heartbeat_off,
          },
        });
      }
      return () => qc.setQueryData(keys.me, prev);
    },
    onError: (_e, _v, rollback) => rollback?.(),
    onSuccess: (me) => qc.setQueryData(keys.me, me),
  });
}

export async function loginWithWidget(fields: Record<string, string | number>): Promise<void> {
  unwrap(await client.POST("/auth/telegram-login", { body: fields as Schemas["WidgetLogin"] }));
}

export function useLogout() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await client.POST("/auth/logout")),
    onSuccess: () => qc.clear(),
  });
}
