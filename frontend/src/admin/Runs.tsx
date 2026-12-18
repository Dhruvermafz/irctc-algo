import { useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ArrowLeft, Ban, ChevronLeft, ChevronRight, ClipboardCheck, Clock, PackageOpen, Plus, RotateCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { StatusBadge } from "@/components/status-badge";
import { adminApi, type Stop } from "@/lib/api";
import { AdminSession, useMeta } from "@/lib/session";
import { addDays, num } from "@/lib/format";
import { cn } from "@/lib/utils";
import { PageHeader, Stat, Stats, useAdmin } from "./kit";
import { RunFlags, type RunSummary } from "./Dashboard";

export function RunsList() {
  const { data: m } = useMeta();
  const [sp, setSp] = useSearchParams();
  const date = sp.get("date") ?? (m ? addDays(m.today, 1) : "");
  const nav = useNavigate();
  const q = useAdmin<RunSummary[]>(["runs", date], `/api/admin/runs?date=${date}`, undefined, !!date);
  const go = (d: string) => setSp({ date: d });
  return (
    <div>
      <PageHeader title="Train runs" desc="Every train departing its origin on the chosen date. Open a run for its seat map and operations.">
        <Button variant="outline" size="icon" aria-label="Previous day" onClick={() => go(addDays(date, -1))}><ChevronLeft /></Button>
        <Input type="date" value={date} onChange={(e) => go(e.target.value)} className="w-40" />
        <Button variant="outline" size="icon" aria-label="Next day" onClick={() => go(addDays(date, 1))}><ChevronRight /></Button>
      </PageHeader>
      <Card><CardContent>
        <Table>
          <TableHeader><TableRow>{["Train", "Departs", "Berths", "Bookings", "Held", "CNF", "RAC", "WL", "Load", ""].map((h) => <TableHead key={h}>{h}</TableHead>)}</TableRow></TableHeader>
          <TableBody>
            {q.data?.map((r) => (
              <TableRow key={r.train} className="cursor-pointer" onClick={() => nav(`/admin/runs/${r.train}/${r.date}`)}>
                <TableCell><span className="font-mono font-medium">{r.train}</span> <span className="text-muted-foreground">{r.name}</span></TableCell>
                <TableCell>{r.departs}</TableCell><TableCell className="tabular">{r.berths}</TableCell><TableCell className="tabular">{num(r.bookings)}</TableCell>
                <TableCell className="tabular">{r.held}</TableCell><TableCell className="tabular">{num(r.cnf)}</TableCell><TableCell className="tabular">{r.rac}</TableCell><TableCell className="tabular">{r.wl}</TableCell>
                <TableCell><LoadBar v={r.loadFactor} /></TableCell><TableCell><RunFlags r={r} /></TableCell>
              </TableRow>
            ))}
            {q.data && !q.data.length && <TableRow><TableCell colSpan={10} className="py-8 text-center text-muted-foreground">No trains start on this date.</TableCell></TableRow>}
          </TableBody>
        </Table>
      </CardContent></Card>
    </div>
  );
}

function LoadBar({ v }: { v: number }) {
  return <div className="flex items-center gap-2"><div className="h-1.5 w-16 overflow-hidden rounded bg-muted"><div className="h-full bg-[#338ced]" style={{ width: `${v * 100}%` }} /></div><span className="text-xs tabular">{(v * 100).toFixed(0)}%</span></div>;
}

interface Berth { no: number; type: string; quota: string; rac: boolean; occ: string; occ2: string; holders: string[] | null }
interface Detail {
  summary: RunSummary; stops: Stop[]; coaches: { coach: string; class: string; berths: Berth[] }[];
  racQueue: Record<string, { pnr: string; name: string; status: string; from: string; to: string }[]>;
  wlQueue: Record<string, { pnr: string; name: string; status: string; from: string; to: string }[]>;
}

const QUOTA_RING: Record<string, string> = { TQ: "ring-[#6a4ce2]", LD: "ring-[#e24d8b]", SS: "ring-[#00a888]", RAC: "ring-[#d28e05]" };

export function RunDetail() {
  const { no, date } = useParams();
  const { can } = AdminSession.use();
  const qc = useQueryClient();
  const q = useAdmin<Detail>(["run", no, date], `/api/admin/runs/${no}/${date}`, 4000);
  const [confirm, setConfirm] = useState<null | { action: string; title: string; desc: string; value?: string }>(null);
  const [delay, setDelay] = useState("");
  const [coachCls, setCoachCls] = useState("");
  const [cls, setCls] = useState("ALL");
  const d = q.data;
  const act = async (action: string, value = "") => {
    try {
      const r = await adminApi<{ message: string }>(`/api/admin/runs/${no}/${date}/action`, { body: { action, value } });
      toast.success(r.message);
      qc.invalidateQueries({ queryKey: ["admin", "run", no, date] });
    } catch (e) { toast.error((e as Error).message); }
  };
  if (!d) return null;
  const s = d.summary;
  const classes = [...new Set(d.coaches.map((c) => c.class))];
  const queue = (qq: Detail["racQueue"]) => Object.entries(qq).flatMap(([c, l]) => l.map((x) => ({ c, ...x })));
  const stopsLabel = d.stops.map((x) => x.station);

  return (
    <div>
      <PageHeader title={`${s.train} · ${s.name}`} desc={`Run date ${s.date} · departs ${s.departs}`}>
        <Button variant="ghost" asChild><Link to={`/admin/runs?date=${date}`}><ArrowLeft /> All runs</Link></Button>
        {can("reservation:view_any") && <Button variant="outline" asChild><Link to={`/admin/bookings?train=${no}&date=${date}`}>Bookings on this run</Link></Button>}
      </PageHeader>
      <Stats>
        <Stat k="Bookings" v={num(s.bookings)} sub={`${s.held} held`} />
        <Stat k="CNF passengers" v={num(s.cnf)} />
        <Stat k="RAC / WL" v={`${s.rac} / ${s.wl}`} />
        <Stat k="Load factor" v={`${(s.loadFactor * 100).toFixed(1)}%`} sub="berth-hops sold" />
        <Stat k="Delay" v={`${s.delay} min`} />
        <Stat k="Actor ops" v={num(s.actorOps)} sub={`${s.berths} berths`} />
      </Stats>

      <Card className="mb-4">
        <CardHeader><CardTitle className="text-sm">Operations</CardTitle><CardDescription>Each action is permission-checked on the server and written to the ledger.</CardDescription></CardHeader>
        <CardContent className="flex flex-wrap items-center gap-2">
          <RunFlags r={s} />
          {can("train:manage") && (s.cancelled
            ? <Button variant="outline" onClick={() => act("restore-run")}><RotateCcw /> Restore run</Button>
            : <Button variant="destructive" onClick={() => setConfirm({ action: "cancel-run", title: "Cancel this train run?", desc: "Every booking is cancelled with a full refund. New bookings are refused." })}><Ban /> Cancel run</Button>)}
          {can("train:manage") && <div className="flex items-center gap-1"><Input className="w-24" type="number" min={0} max={1440} placeholder="min" value={delay} onChange={(e) => setDelay(e.target.value)} /><Button variant="outline" onClick={() => act("delay", delay || "0")}><Clock /> Set delay</Button></div>}
          {can("chart:prepare") && (s.chart
            ? <Button variant="outline" onClick={() => act("unchart")}>Clear chart flag</Button>
            : <Button variant="outline" onClick={() => setConfirm({ action: "chart", title: "Prepare chart?", desc: "Passengers still waitlisted are dropped and refunded. Remaining berths become current-booking only." })}><ClipboardCheck /> Prepare chart</Button>)}
          {can("quota:manage") && <Button variant="outline" onClick={() => act("release-quota")}><PackageOpen /> Release quotas to GN</Button>}
          {can("inventory:manage") && (
            <div className="flex items-center gap-1">
              <Select value={coachCls || classes[0]} onValueChange={setCoachCls}><SelectTrigger className="w-24"><SelectValue /></SelectTrigger><SelectContent>{classes.map((c) => <SelectItem key={c} value={c}>{c}</SelectItem>)}</SelectContent></Select>
              <Button variant="outline" onClick={() => act("add-coach", coachCls || classes[0])}><Plus /> Add coach</Button>
            </div>
          )}
        </CardContent>
      </Card>

      <div className="grid gap-4 xl:grid-cols-[320px_1fr]">
        <div className="space-y-4">
          <Card>
            <CardHeader><CardTitle className="text-sm">Route · {d.stops.length - 1} hops</CardTitle></CardHeader>
            <CardContent className="space-y-1 text-sm">
              {d.stops.map((x, i) => (
                <div key={x.station} className="flex justify-between"><span><span className="mr-2 text-xs text-muted-foreground">{i}</span><b className="font-mono">{x.station}</b></span><span className="tabular text-muted-foreground">{x.arr} / {x.dep} · d{x.day}</span></div>
              ))}
            </CardContent>
          </Card>
          <QueueCard title="RAC queue" rows={queue(d.racQueue)} />
          <QueueCard title="Waitlist" rows={queue(d.wlQueue)} />
        </div>
        <Card>
          <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
            <div className="space-y-1"><CardTitle className="text-sm">Seat map</CardTitle><CardDescription>One bar per hop ({stopsLabel.join(" → ")}). Hover a berth for its holders.</CardDescription></div>
            <Tabs value={cls} onValueChange={setCls}><TabsList>{["ALL", ...classes].map((c) => <TabsTrigger key={c} value={c}>{c === "ALL" ? "All" : c}</TabsTrigger>)}</TabsList></Tabs>
          </CardHeader>
          <CardContent>
            <div className="mb-3 flex flex-wrap gap-3 text-xs text-muted-foreground">
              <Leg c="bg-[#338ced]" t="hop sold" /><Leg c="bg-muted-foreground/25" t="hop free" /><Leg c="bg-[#d28e05]" t="RAC slot" />
              <Leg c="ring-2 ring-[#6a4ce2]" t="Tatkal" /><Leg c="ring-2 ring-[#e24d8b]" t="Ladies" /><Leg c="ring-2 ring-[#00a888]" t="Senior" /><Leg c="ring-2 ring-[#d28e05]" t="RAC berth" />
            </div>
            <div className="flex flex-wrap gap-3">
              {d.coaches.filter((c) => cls === "ALL" || c.class === cls).map((c) => (
                <div key={c.coach} className="rounded-lg border bg-muted/30 p-2">
                  <div className="mb-1.5 text-xs font-semibold">{c.coach} <span className="font-normal text-muted-foreground">{c.class}</span></div>
                  <div className="grid grid-cols-8 gap-1">
                    {c.berths.map((b) => (
                      <Tooltip key={b.no}>
                        <TooltipTrigger asChild>
                          <div className={cn("w-11 rounded bg-card px-1 py-0.5 text-[10px] leading-tight", b.quota !== "GN" && "ring-1", QUOTA_RING[b.quota])}>
                            <div className="flex justify-between"><b>{b.no}</b><span className="text-muted-foreground">{b.type}</span></div>
                            <Hops occ={b.occ} rac={b.rac} />
                            {b.rac && <Hops occ={b.occ2} rac />}
                          </div>
                        </TooltipTrigger>
                        <TooltipContent>{`${c.coach}/${b.no} ${b.type} · ${b.quota}\n${(b.holders ?? []).join("\n") || "empty"}`}</TooltipContent>
                      </Tooltip>
                    ))}
                  </div>
                </div>
              ))}
            </div>
          </CardContent>
        </Card>
      </div>

      <Dialog open={!!confirm} onOpenChange={(o) => !o && setConfirm(null)}>
        <DialogContent>
          <DialogHeader><DialogTitle>{confirm?.title}</DialogTitle><DialogDescription>{confirm?.desc}</DialogDescription></DialogHeader>
          <DialogFooter><Button variant="outline" onClick={() => setConfirm(null)}>Back</Button><Button variant="destructive" onClick={() => { act(confirm!.action, confirm!.value); setConfirm(null); }}>Confirm</Button></DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function Hops({ occ, rac }: { occ: string; rac?: boolean }) {
  return <div className="mt-0.5 flex gap-px">{[...occ].map((ch, i) => <i key={i} className={cn("h-1.5 flex-1 rounded-[1px]", ch === "#" ? (rac ? "bg-[#d28e05]" : "bg-[#338ced]") : "bg-muted-foreground/25")} />)}</div>;
}
const Leg = ({ c, t }: { c: string; t: string }) => <span className="flex items-center gap-1.5"><span className={cn("inline-block size-3 rounded-sm", c)} />{t}</span>;

function QueueCard({ title, rows }: { title: string; rows: { c: string; pnr: string; name: string; status: string; from: string; to: string }[] }) {
  return (
    <Card>
      <CardHeader><CardTitle className="flex items-center gap-2 text-sm">{title} <Badge variant="secondary">{rows.length}</Badge></CardTitle></CardHeader>
      <CardContent className="max-h-64 space-y-1.5 overflow-y-auto text-sm">
        {!rows.length && <p className="text-muted-foreground">Empty</p>}
        {rows.map((r, i) => (
          <div key={i} className="flex items-center justify-between gap-2">
            <StatusBadge s={r.status} />
            <span className="flex-1 truncate">{r.name}</span>
            <Link className="font-mono text-xs text-primary" to={`/admin/bookings?q=${r.pnr}`}>{r.pnr}</Link>
          </div>
        ))}
      </CardContent>
    </Card>
  );
}
