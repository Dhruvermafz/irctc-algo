import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, CheckCircle2, Circle, Search } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusBadge } from "@/components/status-badge";
import { api, type LiveStatus, type PnrPublic, type Train, type Vacancy } from "@/lib/api";
import { useMeta } from "@/lib/session";
import { addDays } from "@/lib/format";
import { cn } from "@/lib/utils";

function PageTitle({ t, d }: { t: string; d: string }) {
  return <div className="mb-6"><h1 className="text-2xl font-semibold tracking-tight">{t}</h1><p className="text-sm text-muted-foreground">{d}</p></div>;
}

// ------------------------------------------------------------------ PNR
export function PnrPage() {
  const [sp, setSp] = useSearchParams();
  const [v, setV] = useState(sp.get("pnr") ?? "");
  const pnr = sp.get("pnr");
  const q = useQuery({ queryKey: ["pnr", pnr], queryFn: () => api<PnrPublic>(`/api/pnr/${pnr}`), enabled: !!pnr && /^\d{10}$/.test(pnr) });
  return (
    <div className="mx-auto max-w-3xl">
      <PageTitle t="PNR status" d="Public enquiry. Passenger names are hidden." />
      <form className="mb-6 flex gap-2" onSubmit={(e) => { e.preventDefault(); setSp({ pnr: v }); }}>
        <Input value={v} onChange={(e) => setV(e.target.value.replace(/\D/g, "").slice(0, 10))} placeholder="10-digit PNR" inputMode="numeric" className="h-11 font-mono text-lg tracking-widest" />
        <Button size="lg" disabled={v.length !== 10}><Search /> Check</Button>
      </form>
      {q.isLoading && <Skeleton className="h-60" />}
      {q.isError && <Alert variant="destructive"><AlertDescription>{(q.error as Error).message}</AlertDescription></Alert>}
      {q.data && (
        <Card>
          <CardHeader>
            <CardTitle>{q.data.trainName} <span className="font-mono text-muted-foreground">{q.data.train}</span></CardTitle>
            <CardDescription className="flex items-center gap-2">{q.data.fromName} <ArrowRight className="size-3.5" /> {q.data.toName} · {q.data.departs} · {q.data.class}/{q.data.quota}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap gap-2">
              <StatusBadge s={q.data.status} />
              <Badge variant={q.data.chartPrepared ? "secondary" : "muted"}>{q.data.chartPrepared ? "Chart prepared" : "Chart not prepared"}</Badge>
              {q.data.delayMinutes > 0 && <Badge variant="warning">{q.data.delayMinutes} min late</Badge>}
              {q.data.runCancelled && <Badge variant="destructive">Train cancelled</Badge>}
            </div>
            <Table>
              <TableHeader><TableRow><TableHead>Passenger</TableHead><TableHead>Booking status</TableHead><TableHead>Current status</TableHead></TableRow></TableHeader>
              <TableBody>{q.data.passengers.map((p) => <TableRow key={p.no}><TableCell>Passenger {p.no}</TableCell><TableCell className="font-mono text-xs">{p.bookingStatus}</TableCell><TableCell><StatusBadge s={p.currentStatus} /></TableCell></TableRow>)}</TableBody>
            </Table>
          </CardContent>
        </Card>
      )}
    </div>
  );
}

// ------------------------------------------------- schedule & live status
type TrainRow = Train & { days: string; from: string; to: string };
function useTrains() { return useQuery({ queryKey: ["trains"], queryFn: () => api<TrainRow[]>("/api/trains") }); }

function TrainDatePicker({ train, setTrain, date, setDate }: { train: string; setTrain: (v: string) => void; date: string; setDate: (v: string) => void }) {
  const trains = useTrains();
  return (
    <Card className="mb-6"><CardContent className="grid gap-3 sm:grid-cols-[2fr_1fr]">
      <div className="space-y-1.5"><Label>Train</Label>
        <Select value={train} onValueChange={setTrain}>
          <SelectTrigger className="h-10"><SelectValue placeholder="Choose a train" /></SelectTrigger>
          <SelectContent>{trains.data?.map((t) => <SelectItem key={t.number} value={t.number}><span className="font-mono">{t.number}</span> {t.name} · {t.from}→{t.to}</SelectItem>)}</SelectContent>
        </Select>
      </div>
      <div className="space-y-1.5"><Label>Run date (from origin)</Label><Input type="date" value={date} onChange={(e) => setDate(e.target.value)} className="h-10" /></div>
    </CardContent></Card>
  );
}

export function SchedulePage() {
  const { data: m } = useMeta();
  const [sp, setSp] = useSearchParams();
  const train = sp.get("train") ?? "22401";
  const date = sp.get("date") ?? m?.today ?? "";
  const upd = (k: string, v: string) => { sp.set(k, v); setSp(sp); };
  const sched = useQuery({ queryKey: ["sched", train], queryFn: () => api<{ train: Train; days: string; stops: { station: string; name: string; arr: string; dep: string; day: number; km: number }[] }>(`/api/trains/${train}`) });
  const live = useQuery({ queryKey: ["live", train, date], queryFn: () => api<LiveStatus>(`/api/live/${train}/${date}`), enabled: !!date, retry: false });
  return (
    <div>
      <PageTitle t="Train schedule & live status" d="Timetable plus a simulated running status driven by delays set in the ops console." />
      <TrainDatePicker train={train} setTrain={(v) => upd("train", v)} date={date} setDate={(v) => upd("date", v)} />
      <div className="grid gap-6 lg:grid-cols-[1.4fr_1fr]">
        <Card>
          <CardHeader>
            <CardTitle>{sched.data?.train.name}</CardTitle>
            <CardDescription>{sched.data?.train.type} · runs <span className="font-mono">{sched.data?.days}</span> · {sched.data?.train.coaches.map((c) => `${c.class}×${c.count}`).join(", ")}</CardDescription>
          </CardHeader>
          <CardContent>
            <Table>
              <TableHeader><TableRow><TableHead>#</TableHead><TableHead>Station</TableHead><TableHead>Arr</TableHead><TableHead>Dep</TableHead><TableHead>Day</TableHead><TableHead className="text-right">Km</TableHead></TableRow></TableHeader>
              <TableBody>{sched.data?.stops.map((s, i) => <TableRow key={s.station}><TableCell className="text-muted-foreground">{i + 1}</TableCell><TableCell><span className="font-medium">{s.name}</span> <span className="font-mono text-xs text-muted-foreground">{s.station}</span></TableCell><TableCell className="tabular">{s.arr}</TableCell><TableCell className="tabular">{s.dep}</TableCell><TableCell>{s.day}</TableCell><TableCell className="text-right tabular">{s.km}</TableCell></TableRow>)}</TableBody>
            </Table>
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle>Live status</CardTitle><CardDescription>Simulated</CardDescription></CardHeader>
          <CardContent>
            {live.isError && <p className="text-sm text-muted-foreground">{(live.error as Error).message}</p>}
            {live.data && (
              <>
                <div className="mb-4">{live.data.cancelled ? <Badge variant="destructive">Cancelled</Badge> : live.data.delayMinutes ? <Badge variant="warning">Running {live.data.delayMinutes} min late</Badge> : <Badge variant="success">On time</Badge>}</div>
                <ol className="relative space-y-4 border-l pl-5">
                  {live.data.stops.map((s) => (
                    <li key={s.station} className="relative">
                      {s.state === "departed" ? <CheckCircle2 className="absolute top-0.5 -left-[27px] size-4 bg-card text-success" /> : <Circle className="absolute top-0.5 -left-[27px] size-4 bg-card text-muted-foreground" />}
                      <div className={cn("font-medium", s.state === "departed" && "text-muted-foreground")}>{s.name}</div>
                      <div className="text-xs text-muted-foreground">sched {s.scheduled} · expected {s.expected}</div>
                    </li>
                  ))}
                </ol>
              </>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

// -------------------------------------------------------- chart vacancy
export function VacancyPage() {
  const { data: m } = useMeta();
  const [sp, setSp] = useSearchParams();
  const train = sp.get("train") ?? "22401";
  const date = sp.get("date") ?? (m ? addDays(m.today, 1) : "");
  const upd = (k: string, v: string) => { sp.set(k, v); setSp(sp); };
  const [cls, setCls] = useState("ALL");
  const q = useQuery({ queryKey: ["vacancy", train, date], queryFn: () => api<Vacancy>(`/api/vacancy/${train}/${date}`), enabled: !!date, retry: false });
  const berths = (q.data?.berths ?? []).filter((b) => cls === "ALL" || b.class === cls);
  const coaches = [...new Set(berths.map((b) => b.coach))];
  return (
    <div>
      <PageTitle t="Chart vacancy" d="After the chart is prepared, see which berths are still free and for which part of the route." />
      <TrainDatePicker train={train} setTrain={(v) => upd("train", v)} date={date} setDate={(v) => upd("date", v)} />
      {q.isError && <Alert variant="destructive"><AlertDescription>{(q.error as Error).message}</AlertDescription></Alert>}
      {q.data && !q.data.chartPrepared && (
        <Alert><AlertTitle>Chart not prepared yet</AlertTitle><AlertDescription>Vacancy is published once the chart is prepared (an ops-console action in this mock).</AlertDescription></Alert>
      )}
      {q.data?.chartPrepared && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-2">
            {["ALL", ...Object.keys(q.data.fullyVacantByClass)].map((c) => <Button key={c} size="sm" variant={cls === c ? "default" : "outline"} onClick={() => setCls(c)}>{c === "ALL" ? "All classes" : `${c} · ${q.data!.fullyVacantByClass[c]} fully free`}</Button>)}
          </div>
          {!berths.length && <Card className="items-center py-10 text-sm text-muted-foreground">No vacant berths — the train is full.</Card>}
          <div className="grid gap-3 md:grid-cols-2">
            {coaches.map((c) => (
              <Card key={c} className="gap-3 py-4">
                <CardHeader><CardTitle className="text-base">Coach {c}</CardTitle></CardHeader>
                <CardContent className="space-y-1 text-sm">
                  {berths.filter((b) => b.coach === c).map((b) => (
                    <div key={b.no} className="flex items-center justify-between gap-2 border-b py-1 last:border-0">
                      <span className="font-mono">{b.no} {b.type}</span>
                      <span className="text-right text-muted-foreground">{b.free.map((f) => `${f[0]}→${f[1]}`).join(", ")}</span>
                    </div>
                  ))}
                </CardContent>
              </Card>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
