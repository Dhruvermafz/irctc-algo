import { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { AlertTriangle, ArrowRight, FileWarning, History, Printer, ShieldCheck, Utensils, XCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { StatusBadge } from "@/components/status-badge";
import { api, type Booking } from "@/lib/api";
import { useMeta } from "@/lib/session";
import { fmtDateTime, foodName, inr, quotaName } from "@/lib/format";
import { Stepper } from "./Passengers";

export default function TicketPage() {
  const { pnr } = useParams();
  const q = useQuery({ queryKey: ["booking", pnr], queryFn: () => api<Booking>(`/api/bookings/${pnr}`) });
  const [cancelOpen, setCancelOpen] = useState(false);
  const [tdrOpen, setTdrOpen] = useState(false);
  if (q.isLoading) return <Skeleton className="h-96" />;
  const b = q.data;
  if (!b) return <Alert variant="destructive"><AlertDescription>{(q.error as Error)?.message}</AlertDescription></Alert>;
  const live = b.status === "CONFIRMED" || b.status === "HELD";
  const canCancel = live && !b.chartPrepared;
  const canTDR = (b.paymentStatus === "PAID" || b.paymentStatus === "PARTIAL_REFUND") && (b.chartPrepared || b.delayMinutes >= 180 || b.status === "CONFIRMED");

  return (
    <div className="mx-auto max-w-4xl">
      {b.status === "CONFIRMED" && <div className="no-print"><Stepper step={3} /></div>}
      {b.status === "FAILED" && <Alert variant="destructive" className="mb-4"><XCircle /><AlertTitle>Payment failed</AlertTitle><AlertDescription>The berths were released. Nothing was charged.</AlertDescription></Alert>}
      {b.status === "EXPIRED" && <Alert variant="destructive" className="mb-4"><XCircle /><AlertTitle>Hold expired</AlertTitle><AlertDescription>Payment wasn't completed in time, so the berths went back to the pool.</AlertDescription></Alert>}
      {b.runCancelled && <Alert variant="destructive" className="mb-4"><AlertTriangle /><AlertTitle>Train run cancelled by the railway</AlertTitle><AlertDescription>A full refund of {inr(b.refund)} has been processed.</AlertDescription></Alert>}
      {b.delayMinutes > 0 && !b.runCancelled && <Alert variant="warning" className="mb-4"><AlertTriangle /><AlertTitle>Running {b.delayMinutes} minutes late (simulated)</AlertTitle></Alert>}

      <Card className="gap-0 overflow-hidden py-0">
        <div className="flex flex-wrap items-center justify-between gap-3 bg-primary px-6 py-4 text-primary-foreground">
          <div>
            <div className="text-xs uppercase tracking-widest opacity-70">Mock e-ticket · not valid for travel</div>
            <div className="text-xl font-semibold">PNR <span className="font-mono tracking-wider">{b.pnr}</span></div>
          </div>
          <span className="rounded-md border-2 border-current px-3 py-1 text-sm font-bold tracking-widest">{b.status}</span>
        </div>
        <CardContent className="space-y-6 py-6">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div><div className="font-semibold">{b.trainName} <span className="font-mono text-muted-foreground">{b.train}</span></div><div className="text-sm text-muted-foreground">{b.class} · {quotaName[b.quota]} quota{b.concession && ` · ${b.concession} concession`}</div></div>
            <div className="text-right text-sm text-muted-foreground">Booked {fmtDateTime(b.createdAt)}</div>
          </div>
          <div className="grid grid-cols-[1fr_auto_1fr] items-center gap-4 rounded-xl bg-muted/50 p-4">
            <div><div className="text-xs text-muted-foreground">Boarding</div><div className="font-semibold">{b.fromName} ({b.from})</div><div className="text-sm">{b.departs}</div></div>
            <ArrowRight className="size-5 text-muted-foreground" />
            <div className="text-right"><div className="text-xs text-muted-foreground">Destination</div><div className="font-semibold">{b.toName} ({b.to})</div><div className="text-sm">{b.arrives}</div></div>
          </div>
          <Table>
            <TableHeader><TableRow><TableHead>#</TableHead><TableHead>Name</TableHead><TableHead>Age / sex</TableHead><TableHead>Booking status</TableHead><TableHead>Current status</TableHead><TableHead className="text-right">Refund</TableHead></TableRow></TableHeader>
            <TableBody>
              {b.passengers.map((p) => (
                <TableRow key={p.no}>
                  <TableCell>{p.no}</TableCell>
                  <TableCell className="font-medium">{p.name}{p.food && <span className="ml-2 inline-flex items-center gap-1 text-xs text-muted-foreground"><Utensils className="size-3" />{foodName[p.food]}</span>}</TableCell>
                  <TableCell>{p.age} {p.gender}</TableCell>
                  <TableCell className="font-mono text-xs">{p.bookingStatus}</TableCell>
                  <TableCell><StatusBadge s={p.currentStatus} />{p.promotions > 0 && <span className="ml-1 text-xs text-success">↑{p.promotions}</span>}</TableCell>
                  <TableCell className="text-right tabular">{p.refund ? inr(p.refund) : "—"}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          <div className="grid gap-3 text-sm sm:grid-cols-4">
            <Kv k="Total fare" v={inr(b.total)} />
            <Kv k="Payment" v={b.paymentStatus.replace("_", " ")} sub={b.paymentId} />
            <Kv k="Refunded" v={inr(b.refund)} />
            <Kv k="Chart" v={b.chartPrepared ? "Prepared" : "Not prepared"} />
          </div>
          {(b.insurance > 0 || b.autoUpgrade) && (
            <div className="flex flex-wrap gap-4 text-xs text-muted-foreground">
              {b.insurance > 0 && <span className="flex items-center gap-1"><ShieldCheck className="size-3.5 text-success" /> Travel insurance (mock) {inr(b.insurance)}</span>}
              {b.autoUpgrade && <span>Considered for auto-upgradation</span>}
            </div>
          )}
          <details className="text-sm">
            <summary className="flex cursor-pointer items-center gap-2 text-muted-foreground"><History className="size-4" /> Booking history</summary>
            <ol className="mt-3 space-y-1.5 border-l pl-4">
              {b.history.map((h, i) => <li key={i}><span className="text-muted-foreground">{fmtDateTime(h.time)}</span> — {h.text}</li>)}
            </ol>
          </details>
        </CardContent>
      </Card>

      <div className="mt-4 flex flex-wrap gap-2 no-print">
        {b.status === "HELD" && <Button variant="brand" asChild><Link to={`/pay/${b.pnr}`}>Complete payment</Link></Button>}
        <Button variant="outline" onClick={() => print()}><Printer /> Print / save PDF</Button>
        {canCancel && <Button variant="outline" className="text-destructive" onClick={() => setCancelOpen(true)}><XCircle /> Cancel ticket</Button>}
        {canTDR && <Button variant="outline" onClick={() => setTdrOpen(true)}><FileWarning /> File TDR</Button>}
        <Button variant="ghost" asChild><Link to="/bookings">All bookings</Link></Button>
      </div>
      <CancelDialog b={b} open={cancelOpen} onOpenChange={setCancelOpen} />
      <TDRDialog b={b} open={tdrOpen} onOpenChange={setTdrOpen} />
    </div>
  );
}

const Kv = ({ k, v, sub }: { k: string; v: string; sub?: string }) => (
  <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{k}</div><div className="font-semibold">{v}</div>{sub && <div className="truncate font-mono text-[11px] text-muted-foreground">{sub}</div>}</div>
);

const CAN_CHARGE: Record<string, number> = { "1A": 240, "2A": 200, "3A": 180, SL: 120, CC: 90, "2S": 60 };

export function CancelDialog({ b, open, onOpenChange }: { b: Booking; open: boolean; onOpenChange: (v: boolean) => void }) {
  const qc = useQueryClient();
  const live = b.passengers.filter((p) => p.currentStatus !== "CAN");
  const [sel, setSel] = useState<number[]>([]);
  const [busy, setBusy] = useState(false);
  const chosen = sel.length ? live.filter((p) => sel.includes(p.no)) : live;
  const paid = b.status === "CONFIRMED";
  const est = paid ? chosen.reduce((s, p) => s + Math.max(0, p.currentStatus.startsWith("CNF") ? (b.quota === "TQ" ? 0 : b.farePerPassenger.total - (CAN_CHARGE[b.class] ?? 120)) : b.farePerPassenger.total - 60), 0) : 0;
  const go = async () => {
    setBusy(true);
    try {
      await api(`/api/bookings/${b.pnr}/cancel`, { body: { passengers: sel } });
      toast.success(paid ? `Cancelled. Refund ${inr(est)} initiated (mock).` : "Booking cancelled.");
      qc.invalidateQueries({ queryKey: ["booking", b.pnr] });
      qc.invalidateQueries({ queryKey: ["mybookings"] });
      onOpenChange(false);
      setSel([]);
    } catch (e) { toast.error((e as Error).message); } finally { setBusy(false); }
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader><DialogTitle>Cancel ticket</DialogTitle><DialogDescription>Select passengers to cancel, or leave all unticked to cancel the whole PNR.</DialogDescription></DialogHeader>
        <div className="space-y-2">
          {live.map((p) => (
            <label key={p.no} className="flex items-center gap-3 rounded-lg border p-3 text-sm">
              <Checkbox checked={sel.includes(p.no)} onCheckedChange={(v) => setSel(v ? [...sel, p.no] : sel.filter((x) => x !== p.no))} />
              <span className="flex-1 font-medium">{p.name}</span><StatusBadge s={p.currentStatus} />
            </label>
          ))}
        </div>
        <div className="rounded-lg bg-muted p-3 text-sm">
          {paid ? <>Estimated refund <b className="tabular">{inr(est)}</b> for {chosen.length} passenger(s).{b.quota === "TQ" && " Confirmed Tatkal berths are not refundable."}</> : "This booking is unpaid, so there's nothing to refund."}
          <div className="text-xs text-muted-foreground">Freed berths go to the next RAC / waitlisted passenger immediately.</div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>Keep ticket</Button>
          <Button variant="destructive" disabled={busy} onClick={go}>{busy ? "Cancelling…" : `Cancel ${sel.length ? sel.length + " passenger(s)" : "whole ticket"}`}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function TDRDialog({ b, open, onOpenChange }: { b: Booking; open: boolean; onOpenChange: (v: boolean) => void }) {
  const { data: m } = useMeta();
  const qc = useQueryClient();
  const [reason, setReason] = useState("");
  const [detail, setDetail] = useState("");
  const [busy, setBusy] = useState(false);
  const go = async () => {
    setBusy(true);
    try {
      const t = await api<{ id: string }>(`/api/bookings/${b.pnr}/tdr`, { body: { reason, detail } });
      toast.success(`TDR ${t.id} filed. The refunds team will review it.`);
      qc.invalidateQueries({ queryKey: ["tdrs"] });
      onOpenChange(false);
    } catch (e) { toast.error((e as Error).message); } finally { setBusy(false); }
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader><DialogTitle>File a TDR</DialogTitle><DialogDescription>A Ticket Deposit Receipt asks for a refund when you couldn't travel and online cancellation isn't possible (for example after the chart is prepared).</DialogDescription></DialogHeader>
        <Select value={reason} onValueChange={setReason}>
          <SelectTrigger><SelectValue placeholder="Choose a reason" /></SelectTrigger>
          <SelectContent>{m?.tdrReasons.map((r) => <SelectItem key={r} value={r}>{r}</SelectItem>)}</SelectContent>
        </Select>
        <Textarea placeholder="Anything the reviewer should know (optional)" value={detail} onChange={(e) => setDetail(e.target.value)} />
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>Close</Button>
          <Button disabled={!reason || busy} onClick={go}>File TDR</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
