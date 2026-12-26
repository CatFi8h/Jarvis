// Admin API hooks. Lists are keyset-paginated on the server ("Load more"
// fetches the next cursor), so tables stay fast with many rows.
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { client, unwrap, type Schemas } from "@/api/client";

type Cursor = string | undefined;
const next = (p: { next_cursor?: string | null }) => p.next_cursor ?? undefined;
const pageSize = 50;

export function useStats() {
  return useQuery({
    queryKey: ["admin", "stats"],
    queryFn: async () => unwrap(await client.GET("/admin/stats")),
    refetchInterval: 60_000,
  });
}

export interface UserFilter {
  q: string;
}

export function useAdminUsers(f: UserFilter) {
  return useInfiniteQuery({
    queryKey: ["admin", "users", f],
    initialPageParam: undefined as Cursor,
    getNextPageParam: next,
    queryFn: async ({ pageParam }) =>
      unwrap(
        await client.GET("/admin/users", {
          params: {
            query: {
              limit: pageSize,
              ...(f.q ? { q: f.q } : {}),
              ...(pageParam ? { cursor: pageParam } : {}),
            },
          },
        }),
      ),
  });
}

export function useUserNotifications(id: number | undefined) {
  return useQuery({
    queryKey: ["admin", "user-notifications", id],
    enabled: id !== undefined,
    queryFn: async () =>
      unwrap(
        await client.GET("/admin/users/{id}/notifications", {
          params: { path: { id: id ?? 0 }, query: { limit: 20 } },
        }),
      ),
  });
}

export function usePatchUser() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, patch }: { id: number; patch: Schemas["AdminUserPatch"] }) =>
      unwrap(await client.PATCH("/admin/users/{id}", { params: { path: { id } }, body: patch })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin"] }),
  });
}

export interface WatchFilter {
  status?: "active" | "paused" | "expired" | "cancelled";
  provider?: string;
  date?: string;
  user_id?: number;
}

export function useAdminWatches(f: WatchFilter, enabled = true) {
  return useInfiniteQuery({
    queryKey: ["admin", "watches", f],
    enabled,
    initialPageParam: undefined as Cursor,
    getNextPageParam: next,
    queryFn: async ({ pageParam }) =>
      unwrap(
        await client.GET("/admin/watches", {
          params: {
            query: {
              limit: pageSize,
              ...(f.status ? { status: f.status } : {}),
              ...(f.provider ? { provider: f.provider } : {}),
              ...(f.date ? { date: f.date } : {}),
              ...(f.user_id ? { user_id: f.user_id } : {}),
              ...(pageParam ? { cursor: pageParam } : {}),
            },
          },
        }),
      ),
  });
}

export function useCancelWatches() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { ids: number[]; reason?: string }) =>
      unwrap(await client.POST("/admin/watches/cancel", { body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["admin"] }),
  });
}

export interface PollFilter {
  provider?: string;
  target?: string;
  ok?: boolean;
}

export function usePollRuns(f: PollFilter) {
  return useInfiniteQuery({
    queryKey: ["admin", "poll-runs", f],
    initialPageParam: undefined as Cursor,
    getNextPageParam: next,
    queryFn: async ({ pageParam }) =>
      unwrap(
        await client.GET("/admin/poll-runs", {
          params: {
            query: {
              limit: pageSize,
              ...(f.provider ? { provider: f.provider } : {}),
              ...(f.target ? { target: f.target } : {}),
              ...(f.ok !== undefined ? { ok: f.ok } : {}),
              ...(pageParam ? { cursor: pageParam } : {}),
            },
          },
        }),
      ),
  });
}

export function usePollErrors(hours = 24) {
  return useQuery({
    queryKey: ["admin", "poll-errors", hours],
    queryFn: async () => unwrap(await client.GET("/admin/poll-errors", { params: { query: { hours } } })),
  });
}

export function useAdminSettings() {
  return useQuery({
    queryKey: ["admin", "settings"],
    queryFn: async () => unwrap(await client.GET("/admin/settings")),
  });
}

export function usePutSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: Record<string, unknown>) =>
      unwrap(await client.PUT("/admin/settings", { body })),
    onSuccess: (data) => {
      qc.setQueryData(["admin", "settings"], data);
      void qc.invalidateQueries({ queryKey: ["admin", "audit"] });
    },
  });
}

export interface AuditFilter {
  actor?: number;
  action?: string;
}

export function useAudit(f: AuditFilter) {
  return useInfiniteQuery({
    queryKey: ["admin", "audit", f],
    initialPageParam: undefined as Cursor,
    getNextPageParam: next,
    queryFn: async ({ pageParam }) =>
      unwrap(
        await client.GET("/admin/audit", {
          params: {
            query: {
              limit: pageSize,
              ...(f.actor ? { actor: f.actor } : {}),
              ...(f.action ? { action: f.action } : {}),
              ...(pageParam ? { cursor: pageParam } : {}),
            },
          },
        }),
      ),
  });
}

export function useBroadcast() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { text: string; lang?: "" | "en" | "ru" | "ka"; dry_run?: boolean }) =>
      unwrap(await client.POST("/admin/broadcast", { body })),
    onSuccess: (_d, v) => {
      if (!v.dry_run) void qc.invalidateQueries({ queryKey: ["admin", "audit"] });
    },
  });
}
