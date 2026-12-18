import { useMemo, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, ChevronLeft, ChevronRight, Info, SlidersHorizontal, Utensils } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { api, type Avail, type DayAvail, type SearchResult } from "@/lib/api";
import { useMeta, SiteSession } from "@/lib/session";
import { addDays, fmtDate, inr, quotaName, tone } from "@/lib/format";
import { cn } from "@/lib/utils";
import { pending } from "./pending";
import { CONCESSION_LABEL } from "./Home";

const SLOTS = [["00–06", 0, 6], ["06–12", 6, 12], ["12–18", 12, 18], ["18–24", 18, 24]] as const;
const hour = (hhmm: string) => +hhmm.slice(0, 2);

export default function TrainList() {
  const [sp, setSp] = useSearchParams();
  const { data: m } = useMeta();
  const from = sp.get("from") ?? "", to = sp.get("to") ?? "", date = sp.get("date") ?? "", quota = sp.get("quota") ?? "GN";
  const conc = sp.get("conc") ?? "", flex = sp.get("flex") === "1";
  const [classes, setClasses] = useState<string[]>(sp.get("cls") ? [sp.get("cls")!] : []);
  const [types, setTypes] = useState<string[]>([]);
  const [dep, setDep] = useState<number[]>([]);
  const [arr, setArr] = useState<number[]>([]);
  const [availOnly, setAvailOnly] = useState(sp.get("avail") === "1");
  const [sort, setSort] = useState("dep");
  const [open, setOpen] = useState<{ train: string; cls: string } | null>(null);

  const q = useQuery({ queryKey: ["search", from, to, date, quota], queryFn: () => api<{ results: SearchResult[] }>(`/api/search?from=${from}&to=${to}&date=${date}&quota=${quota}`) });
  const results = q.data?.results ?? [];
  const allTypes = [...new Set(results.map((r) => r.train.type))];
  const allClasses = [...new Set(results.flatMap((r) => r.availability.map((a) => a.class)))];

  const list = useMemo(() => {
    let l = results.filter((r) => {
      const av = r.availability.filter((a) => !classes.length || classes.includes(a.class));
      if (!av.length) return false;
      if (types.length && !types.includes(r.train.type)) return false;
      if (dep.length && !dep.some((i) => hour(r.depTime) >= SLOTS[i][1] && hour(r.depTime) < SLOTS[i][2])) return false;
      if (arr.length && !arr.some((i) => hour(r.arrTime) >= SLOTS[i][1] && hour(r.arrTime) < SLOTS[i][2])) return false;
      if (availOnly && !av.some((a) => a.bookable && /^(AVAILABLE|CURR)/.test(a.status))) return false;
      return true;
    });
    const best = (r: SearchResult) => Math.max(0, ...r.availability.map((a) => a.free));
    l = [...l].sort((a, b) => sort === "dep" ? a.depTime.localeCompare(b.depTime) : sort === "arr" ? a.arrTime.localeCompare(b.arrTime) : sort === "dur" ? a.durationMin - b.durationMin : best(b) - best(a));
    return l;
  }, [results, classes, types, dep, arr, availOnly, sort]);

  const setDate = (d: string) => { sp.set("date", d); setSp(sp); setOpen(null); };
  const stName = (c: string) => m?.stations.find((s) => s.code === c)?.name ?? c;
  const toggle = <T,>(arr: T[], v: T, set: (x: T[]) => void) => set(arr.includes(v) ? arr.filter((x) => x !== v) : [...arr, v]);
  const activeFilters = classes.length + types.length + dep.length + arr.length + (availOnly ? 1 : 0);

  const filters = (
    <div className="space-y-5 text-sm">
      <FilterGroup title="Class">{allClasses.map((c) => <Check key={c} on={classes.includes(c)} set={() => toggle(classes, c, setClasses)} label={c} />)}</FilterGroup>
      <FilterGroup title="Train type">{allTypes.map((t) => <Check key={t} on={types.includes(t)} set={() => toggle(types, t, setTypes)} label={t} />)}</FilterGroup>
      <FilterGroup title={`Departure from ${from}`}>{SLOTS.map((s, i) => <Check key={i} on={dep.includes(i)} set={() => toggle(dep, i, setDep)} label={s[0]} />)}</FilterGroup>
      <FilterGroup title={`Arrival at ${to}`}>{SLOTS.map((s, i) => <Check key={i} on={arr.includes(i)} set={() => toggle(arr, i, setArr)} label={s[0]} />)}</FilterGroup>
      <Check on={availOnly} set={() => setAvailOnly(!availOnly)} label="Bookable berths only" />
      {activeFilters > 0 && <Button variant="link" className="h-auto p-0" onClick={() => { setClasses([]); setTypes([]); setDep([]); setArr([]); setAvailOnly(false); }}>Clear filters</Button>}
    </div>
  );

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight">{stName(from)} <ArrowRight className="size-5 text-muted-foreground" /> {stName(to)}</h1>
          <p className="text-sm text-muted-foreground">{fmtDate(date, { weekday: "long", day: "numeric", month: "long" })} · {quotaName[quota]} quota{conc && ` · ${CONCESSION_LABEL[conc]} concession`} · {list.length} of {results.length} trains</p>
        </div>
        <div className="flex items-center gap-2">
          <Popover>
            <PopoverTrigger asChild><Button variant="outline" size="sm" className="lg:hidden"><SlidersHorizontal /> Filters {activeFilters > 0 && <Badge variant="secondary">{activeFilters}</Badge>}</Button></PopoverTrigger>
            <PopoverContent align="end">{filters}</PopoverContent>
          </Popover>
          <Select value={sort} onValueChange={setSort}>
            <SelectTrigger size="sm" className="w-44"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="dep">Sort: departure</SelectItem>
              <SelectItem value="arr">Sort: arrival</SelectItem>
              <SelectItem value="dur">Sort: fastest</SelectItem>
              <SelectItem value="avl">Sort: most seats</SelectItem>
            </SelectContent>
          </Select>
          <Button variant="outline" size="sm" asChild><Link to="/">Modify search</Link></Button>
        </div>
      </div>

      {/* date strip */}
      <div className="flex items-center gap-1 overflow-x-auto rounded-xl border bg-card p-1">
        <Button variant="ghost" size="icon" aria-label="Previous day" onClick={() => setDate(addDays(date, -1))} disabled={!!m && date <= m.today}><ChevronLeft /></Button>
        {[-3, -2, -1, 0, 1, 2, 3].map((o) => {
          const d = addDays(date, o);
          const past = !!m && d < m.today;
          return (
            <button key={o} disabled={past} onClick={() => setDate(d)}
              className={cn("min-w-20 flex-1 rounded-lg px-2 py-1.5 text-center text-sm transition disabled:opacity-35", o === 0 ? "bg-primary text-primary-foreground" : "hover:bg-secondary")}>
              <div className="text-[11px] opacity-75">{fmtDate(d, { weekday: "short" })}</div>
              <div className="font-medium">{fmtDate(d, { day: "2-digit", month: "short" })}</div>
            </button>
          );
        })}
        <Button variant="ghost" size="icon" aria-label="Next day" onClick={() => setDate(addDays(date, 1))}><ChevronRight /></Button>
      </div>

      <div className="grid gap-6 lg:grid-cols-[220px_1fr]">
        <aside className="hidden lg:block"><div className="sticky top-24 rounded-xl border bg-card p-4">{filters}</div></aside>
        <div className="space-y-4">
          {q.isLoading && [0, 1, 2].map((i) => <Skeleton key={i} className="h-44 rounded-xl" />)}
          {q.isError && <Alert variant="destructive"><AlertTitle>Search failed</AlertTitle><AlertDescription>{(q.error as Error).message}</AlertDescription></Alert>}
          {!q.isLoading && !list.length && (
            <Card className="items-center py-12 text-center">
              <div className="font-medium">No trains match</div>
              <p className="text-sm text-muted-foreground">{results.length ? "Try clearing some filters." : "No train runs between these stations on this date. Try a nearby date above."}</p>
            </Card>
          )}
          {list.map((r) => (
            <TrainCard key={r.train.number} r={r} classes={classes} quota={quota} conc={conc} flex={flex} from={from} to={to} date={date}
              open={open?.train === r.train.number ? open.cls : null} onOpen={(c) => setOpen(c ? { train: r.train.number, cls: c } : null)} />
          ))}
        </div>
      </div>
    </div>
  );
}

function FilterGroup({ title, children }: { title: string; children: React.ReactNode }) {
  return <div><div className="mb-2 text-xs font-medium uppercase tracking-wider text-muted-foreground">{title}</div><div className="space-y-1.5">{children}</div></div>;
}
function Check({ on, set, label }: { on: boolean; set: () => void; label: string }) {
  return <label className="flex cursor-pointer items-center gap-2"><Checkbox checked={on} onCheckedChange={set} /> {label}</label>;
}

function availTone(a: Avail) {
  if (!a.bookable) return "border-border text-muted-foreground";
  const t = tone(a.status);
  return t === "success" ? "border-success/30 text-success" : t === "warning" ? "border-warning/50 text-[color-mix(in_oklab,var(--warning)_75%,black)]" : "border-destructive/30 text-destructive";
}

function TrainCard({ r, classes, quota, conc, flex, from, to, date, open, onOpen }: {
  r: SearchResult; classes: string[]; quota: string; conc: string; flex: boolean; from: string; to: string; date: string; open: string | null; onOpen: (c: string | null) => void;
}) {
  const t = r.train;
  const av = r.availability.filter((a) => !classes.length || classes.includes(a.class));
  const days = ["S", "M", "T", "W", "T", "F", "S"];
  return (
    <Card className="gap-0 overflow-hidden py-0">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b bg-muted/40 px-5 py-3">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-semibold">{t.name}</span>
          <span className="font-mono text-sm text-muted-foreground">{t.number}</span>
          <Badge variant="secondary">{t.type}</Badge>
          {t.pantry && <Badge variant="muted"><Utensils /> Pantry</Badge>}
          {r.delayMinutes > 0 && <Badge variant="warning">Running {r.delayMinutes} min late</Badge>}
          {r.note && <Badge variant="destructive">{r.note}</Badge>}
        </div>
        <div className="flex items-center gap-0.5 font-mono text-xs" aria-label="Runs on">
          {days.map((d, i) => <span key={i} className={cn("grid size-5 place-items-center rounded", t.runsOn[i] ? "bg-primary/10 text-primary" : "text-muted-foreground/40")}>{d}</span>)}
          <Link to={`/schedule?train=${t.number}`} className="ml-2 font-sans text-primary underline-offset-4 hover:underline">Schedule</Link>
        </div>
      </div>
      <div className="grid grid-cols-[1fr_auto_1fr] items-center gap-4 px-5 py-4">
        <div><div className="text-2xl font-semibold tabular">{r.depTime}</div><div className="text-sm text-muted-foreground">{from} · {r.departs.slice(6)}</div></div>
        <div className="text-center text-xs text-muted-foreground">
          <div>{r.duration}</div>
          <div className="my-1 flex items-center gap-1"><span className="size-1.5 rounded-full bg-border" /><span className="h-px w-16 bg-border sm:w-28" /><span className="size-1.5 rounded-full bg-border" /></div>
          <div>{r.km} km</div>
        </div>
        <div className="text-right"><div className="text-2xl font-semibold tabular">{r.arrTime}</div><div className="text-sm text-muted-foreground">{to} · {r.arrives.slice(6)}</div></div>
      </div>
      <div className="flex gap-2 overflow-x-auto px-5 pb-4">
        {av.map((a) => (
          <button key={a.class} onClick={() => onOpen(open === a.class ? null : a.class)}
            className={cn("min-w-36 rounded-lg border p-2.5 text-left transition hover:shadow-sm", open === a.class && "ring-2 ring-primary", availTone(a))}>
            <div className="flex items-center justify-between text-foreground"><span className="font-semibold">{a.class}</span><span className="text-sm tabular">{inr(a.fare.total)}</span></div>
            <div className="mt-1 text-sm font-semibold">{a.status}</div>
            <div className="text-[11px] text-muted-foreground">{a.name}</div>
          </button>
        ))}
      </div>
      {open && <ClassPanel r={r} cls={open} quota={quota} conc={conc} flex={flex} from={from} to={to} date={date} />}
    </Card>
  );
}

function ClassPanel({ r, cls, quota, conc, flex, from, to, date }: { r: SearchResult; cls: string; quota: string; conc: string; flex: boolean; from: string; to: string; date: string }) {
  const { data: m } = useMeta();
  const { user } = SiteSession.use();
  const nav = useNavigate();
  const start = flex && m ? (addDays(date, -3) < m.today ? m.today : addDays(date, -3)) : date;
  const cal = useQuery({ queryKey: ["cal", r.train.number, from, to, start, quota], queryFn: () => api<DayAvail[]>(`/api/availability/${r.train.number}?from=${from}&to=${to}&date=${start}&quota=${quota}&days=${flex ? 7 : 6}`) });
  const [pick, setPick] = useState(date);
  const day = cal.data?.find((d) => d.date === pick);
  const a = day?.availability.find((x) => x.class === cls) ?? r.availability.find((x) => x.class === cls)!;
  const f = a.fare;
  const concPct = conc && m ? m.concessions[conc] ?? 0 : 0;
  const concAmt = Math.round(f.base * concPct);
  const est = f.total - concAmt - (f.gst ? Math.round(concAmt * 0.05) : 0);

  const book = () => {
    if (!day) return;
    pending.set({ train: r.train, cls, quota, concession: conc, from, to, boardDate: day.date, runDate: day.runDate, avail: a, departs: r.depTime, arrives: r.arrTime, duration: r.duration });
    nav(user ? "/book" : "/login", { state: { from: "/book" } });
  };

  return (
    <div className="border-t bg-muted/30 px-5 py-4">
      <div className="mb-3 flex items-center justify-between text-sm">
        <span className="font-medium">{cls} · {a.name} · {quotaName[quota]}</span>
        <span className="text-muted-foreground">Pick a date</span>
      </div>
      <div className="grid grid-cols-3 gap-2 sm:grid-cols-6 lg:grid-cols-7">
        {cal.isLoading && Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-16" />)}
        {cal.data?.map((d) => {
          const x = d.availability.find((y) => y.class === cls);
          const ok = !!x?.bookable;
          return (
            <button key={d.date} disabled={!ok} onClick={() => setPick(d.date)}
              className={cn("rounded-lg border bg-card p-2 text-left text-xs transition disabled:opacity-50", pick === d.date && "ring-2 ring-primary", x && availTone(x))}>
              <div className="text-foreground">{fmtDate(d.date)}</div>
              <div className="mt-0.5 font-semibold">{(x?.status ?? d.note ?? "—").replace("AVAILABLE-", "AVL ").replace("CURR_AVBL-", "CURR ")}</div>
            </button>
          );
        })}
      </div>
      <div className="mt-4 flex flex-wrap items-end justify-between gap-4">
        <div className="flex flex-wrap gap-x-5 gap-y-1 text-sm text-muted-foreground">
          <span>Base {inr(f.base)}</span>
          {concAmt > 0 && <span className="text-success">Concession −{inr(concAmt)}</span>}
          <span>Reservation {inr(f.reservation)}</span>
          {f.superfast > 0 && <span>Superfast {inr(f.superfast)}</span>}
          {f.tatkal > 0 && <span>Tatkal {inr(f.tatkal)}</span>}
          {f.gst > 0 && <span>GST 5%</span>}
          <Popover>
            <PopoverTrigger className="inline-flex items-center gap-1 text-primary"><Info className="size-3.5" /> Rules</PopoverTrigger>
            <PopoverContent className="text-sm">
              <p className="mb-2 font-medium">Mock fare & refund rules</p>
              <ul className="list-disc space-y-1 pl-4 text-muted-foreground">
                <li>Up to {quota === "TQ" ? 4 : m?.maxPassengers ?? 6} passengers per PNR.</li>
                <li>Confirmed cancellation keeps a flat class charge; RAC/WL keep ₹60.</li>
                {quota === "TQ" && <li>Confirmed Tatkal tickets are not refundable.</li>}
                <li>Berths are held for {Math.round((m?.holdTtlSeconds ?? 300) / 60)} min while you pay.</li>
              </ul>
            </PopoverContent>
          </Popover>
        </div>
        <div className="flex items-center gap-4">
          <div className="text-right">
            <div className="text-xs text-muted-foreground">per passenger</div>
            <div className="text-xl font-semibold tabular">{inr(est)}</div>
          </div>
          <Button variant="brand" size="lg" disabled={!day || !a.bookable} onClick={book}>
            {a.bookable ? `Book ${fmtDate(pick, { day: "2-digit", month: "short" })}` : "Not bookable"}
          </Button>
        </div>
      </div>
    </div>
  );
}
