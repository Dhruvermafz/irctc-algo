export const inr = (n: number | undefined) => "₹" + Number(n || 0).toLocaleString("en-IN");
export const num = (n: number | undefined) => Number(n || 0).toLocaleString("en-IN");

/** YYYY-MM-DD arithmetic in UTC so local timezones never shift the day. */
export function addDays(iso: string, n: number) {
  const d = new Date(iso + "T00:00:00Z");
  d.setUTCDate(d.getUTCDate() + n);
  return d.toISOString().slice(0, 10);
}
export function fmtDate(iso: string, opts: Intl.DateTimeFormatOptions = { weekday: "short", day: "2-digit", month: "short" }) {
  return new Date(iso + "T00:00:00Z").toLocaleDateString("en-IN", { ...opts, timeZone: "UTC" });
}
export const fmtDateTime = (s: string) => new Date(s).toLocaleString("en-IN", { day: "2-digit", month: "short", hour: "2-digit", minute: "2-digit" });
export const uuid = () => (crypto.randomUUID ? crypto.randomUUID() : `${Date.now()}-${Math.random()}`);

export type Tone = "success" | "warning" | "destructive" | "muted" | "secondary";
/** Maps any seat/booking/payment status string to a badge tone. */
export function tone(s: string): Tone {
  if (/^(CNF|CONFIRMED|CAPTURED|PAID|AVAILABLE|CURR_AVBL|APPROVED|ACTIVE)/.test(s)) return "success";
  if (/^(RAC|HELD|PENDING|PARTIAL)/.test(s)) return "warning";
  if (/(WL|FAILED|EXPIRED|REGRET|ABANDONED|REJECTED|CANCELLED$|TRAIN CANCELLED)/.test(s)) return "destructive";
  if (/^(CAN|REFUNDED)/.test(s)) return "muted";
  return "secondary";
}
export const berthName: Record<string, string> = { LB: "Lower", MB: "Middle", UB: "Upper", SL: "Side lower", SU: "Side upper", WS: "Window", MS: "Middle", AS: "Aisle" };
export const quotaName: Record<string, string> = { GN: "General", TQ: "Tatkal", LD: "Ladies", SS: "Senior / Lower berth" };
export const foodName: Record<string, string> = { "": "No food", VEG: "Veg", NONVEG: "Non-veg", JAIN: "Jain" };
