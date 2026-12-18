// Typed client for the RailSutra Go API. Two sessions are kept apart so a
// staff member can have the console and the passenger site open at once.
export type Scope = "site" | "admin";
const KEY: Record<Scope, string> = { site: "rs_token", admin: "rs_admin" };

export const tokens = {
  get: (s: Scope) => sessionStorage.getItem(KEY[s]),
  set: (s: Scope, t: string | null) => (t ? sessionStorage.setItem(KEY[s], t) : sessionStorage.removeItem(KEY[s])),
};

export class ApiError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

type Opts = { method?: string; body?: unknown; headers?: Record<string, string>; scope?: Scope };

export async function api<T = unknown>(path: string, o: Opts = {}): Promise<T> {
  const h: Record<string, string> = { "Content-Type": "application/json", ...(o.headers || {}) };
  const t = tokens.get(o.scope ?? "site");
  if (t) h.Authorization = "Bearer " + t;
  const r = await fetch(path, { method: o.method ?? (o.body ? "POST" : "GET"), headers: h, body: o.body !== undefined ? JSON.stringify(o.body) : undefined });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) {
    if (r.status === 401) window.dispatchEvent(new CustomEvent("rs:unauthorized", { detail: o.scope ?? "site" }));
    throw new ApiError(r.status, j?.error?.code ?? "ERROR", j?.error?.message ?? `Request failed (${r.status})`);
  }
  return j as T;
}
export const adminApi = <T = unknown,>(path: string, o: Omit<Opts, "scope"> = {}) => api<T>(path, { ...o, scope: "admin" });

// ------------------------------------------------------------------ types
export interface Station { code: string; name: string; state: string }
export interface ClassInfo { code: string; name: string; prefix: string; berths: number; ac: boolean; sleeper: boolean; racPerCoach: number }
export interface Meta {
  stations: Station[]; classes: ClassInfo[]; quotas: { code: string; name: string }[];
  announcement: string; bookingOpen: boolean; tatkalOpen: boolean; maintenance: boolean;
  arpDays: number; maxPassengers: number; holdTtlSeconds: number; today: string; serverTime: string;
  concessions: Record<string, number>; insurancePerPax: number; tdrReasons: string[];
}
export interface Fare { base: number; reservation: number; superfast: number; tatkal: number; concession: number; gst: number; total: number }
export interface Avail { class: string; name: string; status: string; free: number; racFree: number; wl: number; fare: Fare; bookable: boolean }
export interface Stop { station: string; arr: string; dep: string; day: number; km: number }
export interface Train { number: string; name: string; type: string; stops: Stop[]; runsOn: boolean[]; coaches: { class: string; count: number }[]; pantry: boolean }
export interface SearchResult {
  train: Train; days: string; fromIdx: number; toIdx: number; departs: string; arrives: string; duration: string;
  durationMin: number; depTime: string; arrTime: string; km: number; availability: Avail[]; delayMinutes: number; runDate: string; note?: string;
}
export interface DayAvail { date: string; runDate: string; runs: boolean; note?: string; availability: Avail[] }
export interface PaxView { no: number; name: string; age: number; gender: string; berthPref: string; food: string; bookingStatus: string; currentStatus: string; refund: number; promotions: number }
export interface Booking {
  pnr: string; userId: string; username: string; train: string; trainName: string; trainType: string; date: string; from: string; to: string;
  fromName: string; toName: string; departs: string; arrives: string; departsAt: string; arrivesAt: string; class: string; quota: string; channel: string;
  status: string; paymentStatus: string; paymentId: string; farePerPassenger: Fare; total: number; refund: number; insurance: number;
  autoUpgrade: boolean; concession: string; createdAt: string; holdExpiresAt: string; confirmedAt: string; passengers: PaxView[];
  history: { time: string; text: string }[]; chartPrepared: boolean; runCancelled: boolean; delayMinutes: number; mobile: string;
}
export interface User { id: string; username: string; name: string; email: string; mobile: string; roles: string[]; suspended: boolean; bot: boolean; createdAt: string; lastLogin: string }
export interface SavedPax { name: string; age: number; gender: string; berthPref: string; food: string; idType: string; senior?: boolean }
export interface TDR { id: string; pnr: string; userId: string; username: string; reason: string; detail: string; status: string; amount: number; filed: string; resolved: string; resolvedBy: string; note: string }
export interface PnrPublic {
  pnr: string; train: string; trainName: string; date: string; from: string; to: string; fromName: string; toName: string; departs: string; arrives: string;
  class: string; quota: string; status: string; chartPrepared: boolean; runCancelled: boolean; delayMinutes: number; passengers: { no: number; bookingStatus: string; currentStatus: string }[];
}
export interface Vacancy { train: string; name: string; date: string; chartPrepared: boolean; stops: string[]; berths: { coach: string; class: string; no: number; type: string; free: string[][] }[]; fullyVacantByClass: Record<string, number> }
export interface LiveStatus { train: string; name: string; date: string; delayMinutes: number; cancelled: boolean; simulated: boolean; stops: { station: string; name: string; scheduled: string; expected: string; state: string; km: number }[] }
