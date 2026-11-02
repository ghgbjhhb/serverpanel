import { api, getToken, type AlertItem } from "../api";
import { createCoalescedRequest } from "../utils/coalescedRequest";

export interface AlertSnapshot { items: AlertItem[]; firing: number }

const retrieve = createCoalescedRequest(async (_authKey: string): Promise<AlertSnapshot> => {
  const { data } = await api.get("/alerts");
  const items: AlertItem[] = data.items ?? [];
  return { items, firing: data.firing ?? items.length };
});

/** Coalesce the shell and dashboard's simultaneous 30-second alert polling. */
export async function loadSharedAlerts(): Promise<AlertSnapshot> {
  const key = getToken();
  if (!key) throw new Error("not signed in");
  return retrieve(key);
}
