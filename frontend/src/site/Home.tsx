import { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { ArrowLeftRight, CalendarDays, Clock3, FileSearch, Radar, Search, Ticket, Zap } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { StationPicker } from "@/components/station-picker";
import { useMeta } from "@/lib/session";
import { addDays, fmtDate } from "@/lib/format";
import { cn } from "@/lib/utils";

export const CONCESSION_LABEL: Record<string, string> = { "": "No concession", DIVYANG: "Divyangjan (PwD)", STUDENT: "Student", PATIENT: "Patient" };

export default function Home() {
  const { data: m } = useMeta();
  const nav = useNavigate();
  const [from, setFrom] = useState("NDLS");
  const [to, setTo] = useState("HWH");
  const [date, setDate] = useState<string | null>(null);
  const [cls, setCls] = useState("ALL");
  const [quota, setQuota] = useState("GN");
  const [conc, setConc] = useState("NONE");
  const [flex, setFlex] = useState(false);
  const [availOnly, setAvailOnly] = useState(false);

  if (!m) return <Skeleton className="h-96 w-full rounded-2xl" />;
  const d = date ?? addDays(m.today, 1);
  const chips = [["Today", m.today], ["Tomorrow", addDays(m.today, 1)], ["Day after", addDays(m.today, 2)]];

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const p = new URLSearchParams({ from, to, date: d, quota });
    if (cls !== "ALL") p.set("cls", cls);
    if (conc !== "NONE" && quota === "GN") p.set("conc", conc);
    if (flex) p.set("flex", "1");
    if (availOnly) p.set("avail", "1");
    nav("/trains?" + p);
  };

  return (
    <div className="space-y-10">
      <section className="grid items-center gap-8 lg:grid-cols-[1fr_1.15fr]">
        <div className="space-y-4">
          <span className="inline-flex items-center gap-2 rounded-full border bg-card px-3 py-1 text-xs text-muted-foreground">
            <span className={cn("size-2 rounded-full", m.tatkalOpen ? "bg-success" : "bg-muted-foreground")} /> Tatkal window {m.tatkalOpen ? "open" : "closed"}
          </span>
          <h1 className="text-4xl font-semibold tracking-tight text-balance md:text-5xl">Book a berth in <span className="text-brand">four calm steps.</span></h1>
          <p className="max-w-md text-muted-foreground">Search, pick a class from a 6-day availability view, add passengers from your master list, pay. Every train here is simulated.</p>
          <ul className="grid max-w-md grid-cols-2 gap-2 text-sm text-muted-foreground">
            <li className="flex items-center gap-2"><Zap className="size-4 text-brand" /> Live RAC / WL promotion</li>
            <li className="flex items-center gap-2"><CalendarDays className="size-4 text-brand" /> Flexible-date calendar</li>
            <li className="flex items-center gap-2"><Clock3 className="size-4 text-brand" /> {Math.round(m.holdTtlSeconds / 60)}-min seat hold</li>
            <li className="flex items-center gap-2"><Ticket className="size-4 text-brand" /> Partial-route seat sharing</li>
          </ul>
        </div>

        <Card className="shadow-lg shadow-primary/5">
          <CardContent>
            <form onSubmit={submit} className="space-y-4">
              <div className="relative grid gap-2 sm:grid-cols-2">
                <StationPicker label="From" stations={m.stations} value={from} onChange={setFrom} />
                <StationPicker label="To" stations={m.stations} value={to} onChange={setTo} />
                <Button type="button" variant="outline" size="icon" aria-label="Swap stations" className="absolute top-1/2 left-1/2 z-10 hidden -translate-x-1/2 -translate-y-1/2 rounded-full bg-background sm:inline-flex"
                  onClick={() => { setFrom(to); setTo(from); }}>
                  <ArrowLeftRight />
                </Button>
              </div>
              <div className="grid gap-3 sm:grid-cols-[1fr_auto]">
                <div className="space-y-1.5">
                  <Label htmlFor="date" className="text-xs uppercase tracking-wider text-muted-foreground">Journey date</Label>
                  <Input id="date" type="date" value={d} min={m.today} max={addDays(m.today, m.arpDays)} onChange={(e) => setDate(e.target.value)} className="h-10" />
                </div>
                <div className="flex items-end gap-1.5">
                  {chips.map(([l, v]) => (
                    <Button key={l} type="button" size="sm" variant={d === v ? "secondary" : "ghost"} className="h-10" onClick={() => setDate(v)}>
                      <span className="flex flex-col leading-tight"><span>{l}</span><span className="text-[10px] text-muted-foreground">{fmtDate(v, { day: "2-digit", month: "short" })}</span></span>
                    </Button>
                  ))}
                </div>
              </div>
              <div className="grid gap-3 sm:grid-cols-3">
                <Field label="Class">
                  <Select value={cls} onValueChange={setCls}>
                    <SelectTrigger className="h-10"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value="ALL">All classes</SelectItem>
                      {m.classes.map((c) => <SelectItem key={c.code} value={c.code}>{c.code} · {c.name}</SelectItem>)}
                    </SelectContent>
                  </Select>
                </Field>
                <Field label="Quota">
                  <Select value={quota} onValueChange={setQuota}>
                    <SelectTrigger className="h-10"><SelectValue /></SelectTrigger>
                    <SelectContent>{m.quotas.map((q) => <SelectItem key={q.code} value={q.code}>{q.name}</SelectItem>)}</SelectContent>
                  </Select>
                </Field>
                <Field label="Concession">
                  <Select value={quota === "GN" ? conc : "NONE"} onValueChange={setConc} disabled={quota !== "GN"}>
                    <SelectTrigger className="h-10"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value="NONE">None</SelectItem>
                      {Object.keys(m.concessions).map((k) => <SelectItem key={k} value={k}>{CONCESSION_LABEL[k] ?? k} · −{Math.round(m.concessions[k] * 100)}% base</SelectItem>)}
                    </SelectContent>
                  </Select>
                </Field>
              </div>
              <div className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
                <label className="flex items-center gap-2"><Checkbox checked={flex} onCheckedChange={(v) => setFlex(!!v)} /> Flexible with date (±3 days)</label>
                <label className="flex items-center gap-2"><Checkbox checked={availOnly} onCheckedChange={(v) => setAvailOnly(!!v)} /> Only trains with bookable berths</label>
              </div>
              <Button type="submit" size="lg" variant="brand" className="w-full" disabled={from === to}>
                <Search /> {from === to ? "Choose two different stations" : "Search trains"}
              </Button>
            </form>
          </CardContent>
        </Card>
      </section>

      <section className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {[
          { to: "/pnr", icon: FileSearch, t: "PNR status", d: "Current berth and waitlist position" },
          { to: "/schedule", icon: Radar, t: "Schedule & live status", d: "Stops, timings, simulated delays" },
          { to: "/vacancy", icon: CalendarDays, t: "Chart vacancy", d: "Free berths after the chart is prepared" },
          { to: "/bookings", icon: Ticket, t: "My bookings", d: "E-tickets, cancellations, TDR" },
        ].map(({ to, icon: I, t, d }) => (
          <Link key={to} to={to} className="group rounded-xl border bg-card p-4 transition hover:border-ring/50 hover:shadow-sm">
            <I className="mb-3 size-5 text-primary" />
            <div className="font-medium group-hover:text-primary">{t}</div>
            <div className="text-sm text-muted-foreground">{d}</div>
          </Link>
        ))}
      </section>

      <section className="grid gap-3 text-sm md:grid-cols-3">
        <Info t="Tatkal (mock rules)" d="Opens one day before the journey; max 4 passengers per PNR; surcharge on the base fare; no refund if a confirmed Tatkal ticket is cancelled." />
        <Info t="Waitlist & RAC" d="RAC passengers share a side-lower berth. Cancellations promote RAC → confirmed and waitlist → RAC automatically, segment by segment." />
        <Info t="Chart preparation" d="When the chart is prepared, passengers still waitlisted are dropped and refunded. Remaining berths show under Chart vacancy." />
      </section>
    </div>
  );
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return <div className="space-y-1.5"><Label className="text-xs uppercase tracking-wider text-muted-foreground">{label}</Label>{children}</div>;
}
function Info({ t, d }: { t: string; d: string }) {
  return <div className="rounded-xl bg-secondary/60 p-4"><div className="mb-1 font-medium">{t}</div><p className="text-muted-foreground">{d}</p></div>;
}
