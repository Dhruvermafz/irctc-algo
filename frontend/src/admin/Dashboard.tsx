import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { Radio } from "lucide-react";
import { Card, CardContent, CardHeader, CardTitle, CardDescription } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { tokens } from "@/lib/api";
import { AdminSession } from "@/lib/session";
import { inr, num } from "@/lib/format";
import { Bars, LineChart, PageHeader, Stat, Stats, useAdmin } from "./kit";

export interface RunSummary {
  train: string; name: string; date: string; departs: string; berths: number; bookings: number; held: number; cnf: number; rac: number; wl: number;
  loadFactor: number; cancelled: boolean; chart: boolean; delay: number; actorOps: number; inboxDepth: number;
}
interface Overview {
  metrics: Record<string, number>; series: { t: number; bookings: number }[]; runs: number; topRuns: RunSummary[]; trains: number; users: number; sessions: number;
  ledger: { total: number }; suspects: number; uptimeSec: number;
}
interface LedgerEvent { seq: number; time: string; kind: string; actor: string; subject: string; data?: Record<string, unknown>; hash: string; prev: string }

export function RunFlags({ r }: { r: RunSummary }) {
  return (
    <span className="flex gap-1">
      {r.cancelled && <Badge variant="destructive">cancelled</Badge>}
      {r.chart && <Badge variant="secondary">charted</Badge>}
      {r.delay > 0 && <Badge variant="warning">+{r.delay}m</Badge>}
    </span>
  );
}

export default function Dashboard() {
  const { can } = AdminSession.use();
  const nav = useNavigate();
  const q = useAdmin<Overview>(["overview"], "/api/admin/overview", 1500);
  const o = q.data;
  const m = o?.metrics ?? {};
  return (
    <div>
      <PageHeader title="Dashboard" desc="Live booking activity across every train-run actor." />
      <Stats>
        <Stat k="Booking attempts" v={num(m.attempts)} />
        <Stat k="Confirmed passengers" v={num(m.cnf)} />
        <Stat k="RAC / waitlisted" v={`${num(m.rac)} / ${num(m.wl)}`} />
        <Stat k="Regret · rate-limited" v={`${num(m.regret)} · ${num(m.rateLimited)}`} />
        <Stat k="Revenue (mock)" v={inr(m.revenue)} sub={`${inr(m.refunds)} refunded`} />
        <Stat k="Promotions" v={num(m.promotions)} sub={`${num(m.expired)} holds expired`} />
      </Stats>
      <div className="grid gap-4 xl:grid-cols-[2fr_1fr]">
        <Card>
          <CardHeader><CardTitle className="text-sm">Booking attempts per second</CardTitle><CardDescription>Last 3 minutes</CardDescription></CardHeader>
          <CardContent><LineChart unit="attempts/s" points={(o?.series ?? []).map((s) => ({ y: s.bookings, label: new Date(s.t * 1000).toLocaleTimeString() }))} /></CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle className="text-sm">Outcome mix</CardTitle><CardDescription>Passengers, since start</CardDescription></CardHeader>
          <CardContent><Bars data={{ Confirmed: m.cnf ?? 0, RAC: m.rac ?? 0, Waitlist: m.wl ?? 0, Regret: m.regret ?? 0, "Rate-limited": m.rateLimited ?? 0 }} /></CardContent>
        </Card>
      </div>
      <div className="mt-4 grid gap-4 xl:grid-cols-[2fr_1fr]">
        <Card>
          <CardHeader><CardTitle className="text-sm">Busiest train runs</CardTitle><CardDescription>{num(o?.runs)} runs live · {o?.users} users · {o?.sessions} sessions · {o?.suspects} fraud suspects</CardDescription></CardHeader>
          <CardContent>
            <Table>
              <TableHeader><TableRow><TableHead>Train</TableHead><TableHead>Date</TableHead><TableHead className="text-right">Bookings</TableHead><TableHead className="text-right">CNF</TableHead><TableHead className="text-right">RAC</TableHead><TableHead className="text-right">WL</TableHead><TableHead className="text-right">Load</TableHead><TableHead /></TableRow></TableHeader>
              <TableBody>
                {(o?.topRuns ?? []).map((r) => (
                  <TableRow key={r.train + r.date} className="cursor-pointer" onClick={() => nav(`/admin/runs/${r.train}/${r.date}`)}>
                    <TableCell><span className="font-mono">{r.train}</span> <span className="text-muted-foreground">{r.name}</span></TableCell>
                    <TableCell>{r.date}</TableCell>
                    <TableCell className="text-right tabular">{num(r.bookings)}</TableCell>
                    <TableCell className="text-right tabular">{num(r.cnf)}</TableCell>
                    <TableCell className="text-right tabular">{num(r.rac)}</TableCell>
                    <TableCell className="text-right tabular">{num(r.wl)}</TableCell>
                    <TableCell className="text-right tabular">{(r.loadFactor * 100).toFixed(1)}%</TableCell>
                    <TableCell><RunFlags r={r} /></TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
        {can("audit:view") ? <LiveFeed /> : <Card><CardContent className="text-sm text-muted-foreground">The live ledger needs audit:view.</CardContent></Card>}
      </div>
    </div>
  );
}

function LiveFeed() {
  const [ev, setEv] = useState<(LedgerEvent | { skipped: string })[]>([]);
  const [on, setOn] = useState(false);
  const buf = useRef<(LedgerEvent | { skipped: string })[]>([]);
  useEffect(() => {
    const es = new EventSource("/api/admin/stream?token=" + encodeURIComponent(tokens.get("admin") ?? ""));
    es.onopen = () => setOn(true);
    es.onerror = () => setOn(false);
    es.onmessage = (e) => buf.current.unshift(JSON.parse(e.data));
    es.addEventListener("skipped", (e) => buf.current.unshift({ skipped: (e as MessageEvent).data }));
    const t = setInterval(() => { if (buf.current.length) { const b = buf.current; buf.current = []; setEv((x) => [...b, ...x].slice(0, 150)); } }, 300);
    return () => { es.close(); clearInterval(t); };
  }, []);
  return (
    <Card>
      <CardHeader><CardTitle className="flex items-center gap-2 text-sm">Live ledger <Badge variant={on ? "success" : "muted"}><Radio /> {on ? "streaming" : "offline"}</Badge></CardTitle></CardHeader>
      <CardContent>
        <div className="h-80 overflow-y-auto rounded-md bg-muted/50 p-2 font-mono text-[11px] leading-5">
          {!ev.length && <span className="text-muted-foreground">Waiting for events…</span>}
          {ev.map((e, i) => "skipped" in e ? (
            <div key={i} className="text-muted-foreground">… {e.skipped} events throttled from view</div>
          ) : (
            <div key={i} className="truncate"><span className="text-muted-foreground">{new Date(e.time).toLocaleTimeString()}</span> <span className="text-[#338ced]">{e.kind}</span> {e.subject} <span className="text-muted-foreground">· {e.actor}</span></div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}
