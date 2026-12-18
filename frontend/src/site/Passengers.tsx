import { useMemo, useRef, useState } from "react";
import { Navigate, useNavigate } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import { ArrowRight, BookUser, Plus, ShieldCheck, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Checkbox } from "@/components/ui/checkbox";
import { Switch } from "@/components/ui/switch";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Separator } from "@/components/ui/separator";
import { api, ApiError, type Booking, type SavedPax } from "@/lib/api";
import { SiteSession, useMeta } from "@/lib/session";
import { berthName, fmtDate, foodName, inr, quotaName, uuid } from "@/lib/format";
import { pending } from "./pending";
import { CONCESSION_LABEL } from "./Home";

interface Row { key: string; name: string; age: string; gender: string; berthPref: string; food: string }
const blank = (): Row => ({ key: uuid(), name: "", age: "", gender: "M", berthPref: "", food: "" });

export function Stepper({ step }: { step: number }) {
  const steps = ["Train", "Passengers", "Review & pay", "E-ticket"];
  return (
    <ol className="mb-6 flex items-center gap-2 text-sm">
      {steps.map((s, i) => (
        <li key={s} className="flex items-center gap-2">
          <span className={`grid size-6 place-items-center rounded-full text-xs font-semibold ${i < step ? "bg-primary text-primary-foreground" : i === step ? "bg-brand text-white" : "bg-muted text-muted-foreground"}`}>{i + 1}</span>
          <span className={i === step ? "font-medium" : "text-muted-foreground hidden sm:inline"}>{s}</span>
          {i < steps.length - 1 && <span className="h-px w-6 bg-border sm:w-10" />}
        </li>
      ))}
    </ol>
  );
}

export default function Passengers() {
  const p = pending.get();
  const { data: m } = useMeta();
  const { user } = SiteSession.use();
  const nav = useNavigate();
  const master = useQuery({ queryKey: ["master"], queryFn: () => api<SavedPax[]>("/api/me/passengers") });
  const [rows, setRows] = useState<Row[]>(() => [{ ...blank(), name: user?.name ?? "" }]);
  const [mobile, setMobile] = useState(user?.mobile ?? "");
  const [opts, setOpts] = useState({ onlyConfirmed: false, lowerBerthOnly: false, sameCoach: false, autoUpgrade: true, insurance: true });
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const idem = useRef(uuid()); // one key per form: retries and double clicks can't double-book

  const fare = p?.avail.fare;
  const n = rows.length;
  const totals = useMemo(() => {
    if (!fare || !m) return null;
    const concPct = p?.concession ? m.concessions[p.concession] ?? 0 : 0;
    const conc = Math.round(fare.base * concPct);
    const sub = fare.base - conc + fare.reservation + fare.superfast + fare.tatkal;
    const gst = fare.gst ? Math.round(sub * 0.05) : 0;
    const per = sub + gst;
    const ins = opts.insurance ? m.insurancePerPax * n : 0;
    return { conc, per, gst, ins, total: per * n + ins };
  }, [fare, m, p, n, opts.insurance]);

  if (!p) return <Navigate to="/" replace />;
  if (!m || !totals) return null;
  const ci = m.classes.find((c) => c.code === p.cls)!;
  const max = p.quota === "TQ" ? Math.min(4, m.maxPassengers) : m.maxPassengers;
  const prefs = ci.sleeper ? ["LB", "MB", "UB", "SL", "SU"] : ["WS", "AS", "MS"];
  const set = (k: string, patch: Partial<Row>) => setRows((r) => r.map((x) => (x.key === k ? { ...x, ...patch } : x)));
  const addSaved = (s: SavedPax) => {
    if (rows.length >= max) return toast.error(`Maximum ${max} passengers`);
    const row = { key: uuid(), name: s.name, age: String(s.age), gender: s.gender, berthPref: prefs.includes(s.berthPref) ? s.berthPref : "", food: p.train.pantry ? s.food : "" };
    setRows((r) => (r.length === 1 && !r[0].age ? [row] : [...r, row]));
  };

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    setBusy(true);
    try {
      const j = await api<{ booking: Booking }>("/api/bookings", {
        headers: { "Idempotency-Key": idem.current },
        body: {
          train: p.train.number, date: p.runDate, from: p.from, to: p.to, class: p.cls, quota: p.quota, concession: p.concession, mobile,
          passengers: rows.map((r) => ({ name: r.name, age: +r.age, gender: r.gender, berthPref: r.berthPref, food: r.food })), ...opts,
        },
      });
      nav(`/pay/${j.booking.pnr}`);
    } catch (e) {
      setErr((e as ApiError).message);
      idem.current = uuid(); // a refused booking may be retried with new details
    } finally {
      setBusy(false);
    }
  };

  return (
    <form onSubmit={submit}>
      <Stepper step={1} />
      <div className="grid gap-6 lg:grid-cols-[1fr_340px]">
        <div className="space-y-5">
          <Card>
            <CardHeader className="flex flex-row items-center justify-between">
              <div className="space-y-1"><CardTitle>Passengers</CardTitle><CardDescription>Up to {max} per ticket. Names as on a photo ID.</CardDescription></div>
              <DropdownMenu>
                <DropdownMenuTrigger asChild><Button type="button" variant="outline" size="sm"><BookUser /> Master list</Button></DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="w-64">
                  <DropdownMenuLabel className="text-xs text-muted-foreground">Add a saved passenger</DropdownMenuLabel>
                  {(master.data ?? []).map((s, i) => (
                    <DropdownMenuItem key={i} onSelect={() => addSaved(s)}>
                      <span className="flex-1">{s.name}</span><span className="text-xs text-muted-foreground">{s.age} · {s.gender}</span>
                    </DropdownMenuItem>
                  ))}
                  {!master.data?.length && <div className="px-2 py-1.5 text-sm text-muted-foreground">No saved passengers yet. Add them under Profile.</div>}
                </DropdownMenuContent>
              </DropdownMenu>
            </CardHeader>
            <CardContent className="space-y-3">
              {rows.map((r, i) => (
                <div key={r.key} className="grid gap-3 rounded-lg border p-3 sm:grid-cols-[24px_1fr_80px_120px] md:grid-cols-[24px_1fr_76px_116px_140px_auto]">
                  <span className="hidden pt-2 text-sm font-medium text-muted-foreground sm:block">{i + 1}</span>
                  <Input required minLength={2} placeholder="Full name" value={r.name} onChange={(e) => set(r.key, { name: e.target.value })} aria-label={`Passenger ${i + 1} name`} />
                  <Input required type="number" min={1} max={125} placeholder="Age" value={r.age} onChange={(e) => set(r.key, { age: e.target.value })} aria-label="Age" />
                  <Select value={r.gender} onValueChange={(v) => set(r.key, { gender: v })}>
                    <SelectTrigger aria-label="Gender"><SelectValue /></SelectTrigger>
                    <SelectContent><SelectItem value="M">Male</SelectItem><SelectItem value="F">Female</SelectItem><SelectItem value="T">Transgender</SelectItem></SelectContent>
                  </Select>
                  <Select value={r.berthPref || "NP"} onValueChange={(v) => set(r.key, { berthPref: v === "NP" ? "" : v })}>
                    <SelectTrigger aria-label="Berth preference"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value="NP">No preference</SelectItem>
                      {prefs.map((x) => <SelectItem key={x} value={x}>{berthName[x]} ({x})</SelectItem>)}
                    </SelectContent>
                  </Select>
                  <div className="flex items-center gap-2">
                    {p.train.pantry && (
                      <Select value={r.food || "NONE"} onValueChange={(v) => set(r.key, { food: v === "NONE" ? "" : v })}>
                        <SelectTrigger aria-label="Food" className="w-28"><SelectValue /></SelectTrigger>
                        <SelectContent>{["NONE", "VEG", "NONVEG", "JAIN"].map((f) => <SelectItem key={f} value={f}>{foodName[f === "NONE" ? "" : f]}</SelectItem>)}</SelectContent>
                      </Select>
                    )}
                    <Button type="button" variant="ghost" size="icon" aria-label="Remove passenger" disabled={rows.length === 1} onClick={() => setRows((x) => x.filter((y) => y.key !== r.key))}><Trash2 /></Button>
                  </div>
                </div>
              ))}
              <Button type="button" variant="outline" size="sm" disabled={rows.length >= max} onClick={() => setRows((r) => [...r, blank()])}><Plus /> Add passenger</Button>
              <p className="text-xs text-muted-foreground">Seniors (60+) and women 45+ are given lower berths when possible. {p.quota === "LD" && "Ladies quota: female passengers only. "}{p.quota === "SS" && "Senior quota: 60+ or women 45+."}</p>
            </CardContent>
          </Card>

          <Card>
            <CardHeader><CardTitle>Booking preferences</CardTitle><CardDescription>If a condition can't be met, nothing is booked and nothing is charged.</CardDescription></CardHeader>
            <CardContent className="grid gap-3 sm:grid-cols-2">
              <Opt on={opts.onlyConfirmed} set={(v) => setOpts({ ...opts, onlyConfirmed: v })} t="Book only if all berths are confirmed" />
              <Opt on={opts.lowerBerthOnly} set={(v) => setOpts({ ...opts, lowerBerthOnly: v })} t="Book only if at least one lower berth" />
              <Opt on={opts.sameCoach} set={(v) => setOpts({ ...opts, sameCoach: v })} t="All passengers in the same coach" />
              <Opt on={opts.autoUpgrade} set={(v) => setOpts({ ...opts, autoUpgrade: v })} t="Consider for auto-upgradation" />
            </CardContent>
          </Card>

          <Card>
            <CardContent className="grid gap-5 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="mobile">Mobile for booking SMS (mock)</Label>
                <Input id="mobile" inputMode="numeric" pattern="[0-9]{10}" placeholder="10-digit number" value={mobile} onChange={(e) => setMobile(e.target.value)} />
              </div>
              <label className="flex items-start gap-3 rounded-lg border p-3">
                <Switch checked={opts.insurance} onCheckedChange={(v) => setOpts({ ...opts, insurance: v })} className="mt-0.5" />
                <span className="text-sm"><span className="flex items-center gap-1 font-medium"><ShieldCheck className="size-4 text-success" /> Travel insurance</span><span className="text-muted-foreground">{inr(m.insurancePerPax)} per passenger (mock cover)</span></span>
              </label>
            </CardContent>
          </Card>
        </div>

        <aside className="space-y-4 lg:sticky lg:top-24 lg:self-start">
          <Card className="gap-4">
            <CardHeader>
              <CardTitle className="text-base">{p.train.name}</CardTitle>
              <CardDescription>{p.train.number} · {p.cls} · {quotaName[p.quota]}{p.concession && ` · ${CONCESSION_LABEL[p.concession]}`}</CardDescription>
            </CardHeader>
            <CardContent className="space-y-3 text-sm">
              <div className="flex items-center justify-between">
                <div><div className="text-lg font-semibold">{p.departs}</div><div className="text-muted-foreground">{p.from}</div></div>
                <div className="text-center text-xs text-muted-foreground">{p.duration}<ArrowRight className="mx-auto size-4" /></div>
                <div className="text-right"><div className="text-lg font-semibold">{p.arrives}</div><div className="text-muted-foreground">{p.to}</div></div>
              </div>
              <div className="rounded-md bg-muted px-3 py-2">Boarding {fmtDate(p.boardDate, { weekday: "long", day: "numeric", month: "short" })} · seen as <b>{p.avail.status}</b></div>
              <Separator />
              <Line l={`Fare × ${n}`} v={inr((fare!.base + fare!.reservation + fare!.superfast + fare!.tatkal) * n)} />
              {totals.conc > 0 && <Line l="Concession" v={"−" + inr(totals.conc * n)} cls="text-success" />}
              {totals.gst > 0 && <Line l="GST" v={inr(totals.gst * n)} />}
              {totals.ins > 0 && <Line l="Insurance" v={inr(totals.ins)} />}
              <Separator />
              <Line l="Total" v={inr(totals.total)} cls="text-base font-semibold" />
            </CardContent>
          </Card>
          {err && <Alert variant="destructive"><AlertTitle>Not booked</AlertTitle><AlertDescription>{err}</AlertDescription></Alert>}
          <Button type="submit" size="lg" variant="brand" className="w-full" disabled={busy}>{busy ? "Holding berths…" : <>Continue to payment <ArrowRight /></>}</Button>
          <p className="text-center text-xs text-muted-foreground">Berths are allotted now and held for {Math.round(m.holdTtlSeconds / 60)} minutes.</p>
        </aside>
      </div>
    </form>
  );
}

function Opt({ on, set, t }: { on: boolean; set: (v: boolean) => void; t: string }) {
  return <label className="flex cursor-pointer items-center gap-3 rounded-lg border p-3 text-sm hover:bg-muted/40"><Checkbox checked={on} onCheckedChange={(v) => set(!!v)} /> {t}</label>;
}
function Line({ l, v, cls = "" }: { l: string; v: string; cls?: string }) {
  return <div className={`flex justify-between tabular ${cls}`}><span className={cls ? "" : "text-muted-foreground"}>{l}</span><span>{v}</span></div>;
}
