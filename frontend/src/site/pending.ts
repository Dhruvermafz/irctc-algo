import type { Avail, Train } from "@/lib/api";

/** The train/class the passenger picked, carried from the list to the passenger form. */
export interface Pending {
  train: Train;
  cls: string;
  quota: string;
  concession: string;
  from: string;
  to: string;
  boardDate: string;
  runDate: string;
  avail: Avail;
  departs: string;
  arrives: string;
  duration: string;
}

export const pending = {
  get(): Pending | null {
    try { return JSON.parse(sessionStorage.getItem("rs_pending") || "null"); } catch { return null; }
  },
  set(p: Pending) { sessionStorage.setItem("rs_pending", JSON.stringify(p)); },
};
