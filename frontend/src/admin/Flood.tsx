import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { CheckCircle2, OctagonX, Play, Square } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api, adminApi, type Train } from "@/lib/api";
import { useMeta } from "@/lib/session";
import { addDays, num } from "@/lib/format";
import { Bars, LineChart, PageHeader, Stat, useAdmin } from "./kit";

interface Report {
  id: string; status: string; config: Cfg; elapsedSec: number; sent: number; done: number; bookingsPerSec: number; outcomes: Record<string, number>;
  latencyMs: { p50: number; p90: number; p99: number; max: number; avg: number }; paid: number; payFailed: number; cancelled: number;
  uniquePnrs: number; logicalRequests: number; idempotentReplays: number; idempotencyHeld?: boolean | null;
  audit?: { ok: boolean; runs: number; berths: number; activePassengers: number; violations: string[]; tookMs: number };
  errorSamples: string[]; series: { t: number; done: number }[];
}
interface Cfg { mode: string; via: string; total: number; concurrency: number; train: string; date: string; class: string; quota: string; paxMin: number; paxMax: number; payPct: number; failPayPct: number; cancelPct: number; daysAhead: number }

const MODES = [
  ["storm", "Storm", "Random trains, dates, classes and segments"],
  ["rush", "Tatkal rush", "Everyone books one train / class at once"],
  ["retry-storm", "Retry storm", "Each booking sent 3× with one idempotency key"],
  ["churn", "Churn", "Heavy cancellations to drive promotions"],
] as const;

export default function Flood() {
  const { data: m } = useMeta();
  const qc = useQueryClient();
  const trains = useQuery({ queryKey: ["trains"], queryFn: () => api<(Train & { days: string })[]>("/api/trains") });
  const f = useAdmin<{ current: Report | null; history: Report[] }>(["flood"], "/api/admin/flood", 500);
  const [c, setC] = useState<Cfg>({ mode: "storm", via: "http", total: 20000, concurrency: 200, train: "22401", date: "", class: "SL", quota: "GN", paxMin: 1, paxMax: 4, payPct: 75, failPayPct: 5, cancelPct: 8, daysAhead: 14 });
  const cur = f.data?.current;
  const running = cur?.status === "running";
  const t = trains.data?.find((x) => x.number === c.train);
  const n = (k: keyof Cfg) => ({ value: c[k] as number, type: "number", onChange: (e: React.ChangeEvent<HTMLInputElement>) => setC({ ...c, [k]: +e.target.value }) });

  const start = async () => {
    try {
      await adminApi("/api/admin/flood", { body: { ...c, date: c.date || (m ? addDays(m.today, 2) : "") } });
      toast.success("Flood started");
      qc.invalidateQueries({ queryKey: ["admin", "flood"] });
    } catch (e) { toast.error((e as Error).message); }
  };
  const s = cur?.series ?? [];
  const rate = s.map((p, i) => ({ y: i ? Math.max(0, Math.round((p.done - s[i - 1].done) / Math.max(0.05, p.t - s[i - 1].t))) : 0, label: p.t.toFixed(1) + "s" }));

  return (
    <div>
      <PageHeader title="Flood Lab" desc="Fire concurrent mock bookings, then rebuild every berth from passenger records to prove nothing was sold twice." />
      <Card className="mb-4">
        <CardContent className="space-y-5">
          <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
            {MODES.map(([v, l, d]) => (
              <button key={v} onClick={() => setC({ ...c, mode: v })} className={`rounded-lg border p-3 text-left transition ${c.mode === v ? "border-primary ring-1 ring-primary" : "hover:bg-accent"}`}>
                <div className="text-sm font-medium">{l}</div><div className="text-xs text-muted-foreground">{d}</div>
              </button>
            ))}
          </div>
          <div className="grid grid-cols-2 gap-3 md:grid-cols-4 xl:grid-cols-8">
            <F l="Via"><Select value={c.via} onValueChange={(v) => setC({ ...c, via: v })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent><SelectItem value="http">HTTP</SelectItem><SelectItem value="engine">Engine</SelectItem></SelectContent></Select></F>
            <F l="Total bookings"><Input min={1} max={200000} {...n("total")} /></F>
            <F l="Concurrency"><Input min={1} max={1000} {...n("concurrency")} /></F>
            <F l="Pax min–max"><div className="flex gap-1"><Input min={1} max={6} {...n("paxMin")} /><Input min={1} max={6} {...n("paxMax")} /></div></F>
            <F l="Pay ok %"><Input min={0} max={100} {...n("payPct")} /></F>
            <F l="Pay fail %"><Input min={0} max={100} {...n("failPayPct")} /></F>
            <F l="Cancel %"><Input min={0} max={100} {...n("cancelPct")} /></F>
            <F l="Quota"><Select value={c.quota} onValueChange={(v) => setC({ ...c, quota: v })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent><SelectItem value="GN">GN</SelectItem><SelectItem value="TQ">TQ</SelectItem></SelectContent></Select></F>
          </div>
          {c.mode === "rush" ? (
            <div className="grid gap-3 md:grid-cols-3">
              <F l="Train"><Select value={c.train} onValueChange={(v) => setC({ ...c, train: v, class: trains.data?.find((x) => x.number === v)?.coaches[0].class ?? "SL" })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent>{trains.data?.map((x) => <SelectItem key={x.number} value={x.number}>{x.number} {x.name}</SelectItem>)}</SelectContent></Select></F>
              <F l="Run date"><Input type="date" value={c.date || (m ? addDays(m.today, 2) : "")} onChange={(e) => setC({ ...c, date: e.target.value })} /></F>
              <F l="Class"><Select value={c.class} onValueChange={(v) => setC({ ...c, class: v })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent>{t?.coaches.map((x) => <SelectItem key={x.class} value={x.class}>{x.class}</SelectItem>)}</SelectContent></Select></F>
            </div>
          ) : (
            <div className="grid gap-3 md:grid-cols-4"><F l="Days ahead"><Input min={1} max={60} {...n("daysAhead")} /></F></div>
          )}
          <div className="flex gap-2">
            <Button onClick={start} disabled={running}><Play /> Start flood</Button>
            <Button variant="outline" disabled={!running} onClick={() => adminApi("/api/admin/flood/stop", { method: "POST" }).then(() => toast("Stop requested"))}><Square /> Stop</Button>
          </div>
        </CardContent>
      </Card>

      {cur && (
        <div className="grid gap-4 xl:grid-cols-[1.6fr_1fr]">
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2 text-sm">{cur.id} <Badge variant={running ? "warning" : cur.status === "done" ? "success" : "muted"}>{cur.status}</Badge></CardTitle>
              <CardDescription>{cur.config.mode} via {cur.config.via} · {cur.config.concurrency} workers</CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="h-2 overflow-hidden rounded-full bg-muted"><div className="h-full bg-[#338ced] transition-all" style={{ width: `${(cur.done / cur.config.total) * 100}%` }} /></div>
              <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
                <Stat k={`of ${num(cur.config.total)}`} v={num(cur.done)} />
                <Stat k="bookings / sec" v={num(Math.round(cur.bookingsPerSec))} />
                <Stat k="p50 / p99 ms" v={cur.latencyMs.p50 ? `${cur.latencyMs.p50.toFixed(1)} / ${cur.latencyMs.p99.toFixed(1)}` : "…"} />
                <Stat k="elapsed" v={`${cur.elapsedSec.toFixed(1)}s`} />
                <Stat k="paid" v={num(cur.paid)} />
                <Stat k="pay failed" v={num(cur.payFailed)} />
                <Stat k="cancelled" v={num(cur.cancelled)} />
                <Stat k="max ms" v={cur.latencyMs.max ? cur.latencyMs.max.toFixed(0) : "…"} />
              </div>
              {rate.length > 1 && <LineChart unit="bookings/s" points={rate} height={150} />}
              {!!cur.errorSamples?.length && <details className="text-xs"><summary className="cursor-pointer text-muted-foreground">{cur.errorSamples.length} error samples</summary><pre className="mt-2 whitespace-pre-wrap">{cur.errorSamples.join("\n")}</pre></details>}
            </CardContent>
          </Card>
          <Card>
            <CardHeader><CardTitle className="text-sm">Outcomes per request</CardTitle></CardHeader>
            <CardContent className="space-y-4">
              <Bars data={cur.outcomes ?? {}} />
              {cur.audit && (
                <Alert variant={cur.audit.ok ? "success" : "destructive"}>
                  {cur.audit.ok ? <CheckCircle2 /> : <OctagonX />}
                  <AlertTitle>{cur.audit.ok ? "Invariant holds" : "INVARIANT VIOLATED"}</AlertTitle>
                  <AlertDescription>{num(cur.audit.activePassengers)} live passengers on {num(cur.audit.berths)} berths in {cur.audit.runs} runs re-checked in {cur.audit.tookMs} ms. {cur.audit.violations.join(" · ")}</AlertDescription>
                </Alert>
              )}
              {cur.idempotencyHeld != null && (
                <Alert variant={cur.idempotencyHeld ? "success" : "destructive"}>
                  <AlertTitle>{cur.idempotencyHeld ? "Idempotency held" : "Idempotency broken"}</AlertTitle>
                  <AlertDescription>{num(cur.logicalRequests)} logical requests → {num(cur.uniquePnrs)} PNRs; {num(cur.idempotentReplays)} duplicate sends answered from the replay cache.</AlertDescription>
                </Alert>
              )}
            </CardContent>
          </Card>
        </div>
      )}

      {!!f.data?.history.length && (
        <Card className="mt-4">
          <CardHeader><CardTitle className="text-sm">History</CardTitle></CardHeader>
          <CardContent>
            <Table>
              <TableHeader><TableRow>{["ID", "Mode", "Via", "Done", "Rate/s", "p50", "p99", "CNF", "WL", "Regret", "Audit"].map((h) => <TableHead key={h}>{h}</TableHead>)}</TableRow></TableHeader>
              <TableBody>
                {f.data.history.map((h) => (
                  <TableRow key={h.id}>
                    <TableCell className="font-mono">{h.id}</TableCell><TableCell>{h.config.mode}</TableCell><TableCell>{h.config.via}</TableCell>
                    <TableCell className="tabular">{num(h.done)}</TableCell><TableCell className="tabular">{num(Math.round(h.bookingsPerSec))}</TableCell>
                    <TableCell className="tabular">{h.latencyMs.p50.toFixed(1)}</TableCell><TableCell className="tabular">{h.latencyMs.p99.toFixed(1)}</TableCell>
                    <TableCell className="tabular">{num(h.outcomes.CNF)}</TableCell><TableCell className="tabular">{num(h.outcomes.WL)}</TableCell><TableCell className="tabular">{num(h.outcomes.REGRET)}</TableCell>
                    <TableCell>{h.audit?.ok ? <Badge variant="success">ok</Badge> : <Badge variant="destructive">fail</Badge>}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      )}
    </div>
  );
}

function F({ l, children }: { l: string; children: React.ReactNode }) {
  return <div className="space-y-1.5"><Label className="text-xs text-muted-foreground">{l}</Label>{children}</div>;
}
