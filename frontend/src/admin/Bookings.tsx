import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Search } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { StatusBadge } from "@/components/status-badge";
import { adminApi, type Booking } from "@/lib/api";
import { AdminSession } from "@/lib/session";
import { fmtDateTime, inr } from "@/lib/format";
import { PageHeader, useAdmin } from "./kit";

export default function Bookings() {
  const [sp, setSp] = useSearchParams();
  const [form, setForm] = useState({ q: sp.get("q") ?? "", status: sp.get("status") ?? "", train: sp.get("train") ?? "", date: sp.get("date") ?? "", channel: sp.get("channel") ?? "" });
  const params = new URLSearchParams({ ...Object.fromEntries(sp), limit: "300" });
  const q = useAdmin<Booking[]>(["bookings", params.toString()], `/api/admin/bookings?${params}`);
  const [open, setOpen] = useState<string | null>(null);
  const apply = (e: React.FormEvent) => { e.preventDefault(); setSp(Object.fromEntries(Object.entries(form).filter(([, v]) => v))); };
  const any = (v: string) => (v === "ANY" ? "" : v);
  return (
    <div>
      <PageHeader title="Bookings / PNR" desc="Search across every train run. Open a row to act on it." />
      <form onSubmit={apply} className="mb-4 grid gap-2 sm:grid-cols-2 lg:grid-cols-[2fr_1fr_1fr_1fr_1fr_auto]">
        <div className="relative"><Search className="absolute top-2.5 left-2.5 size-4 text-muted-foreground" /><Input className="pl-8" placeholder="PNR, passenger or username" value={form.q} onChange={(e) => setForm({ ...form, q: e.target.value })} /></div>
        <Select value={form.status || "ANY"} onValueChange={(v) => setForm({ ...form, status: any(v) })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent><SelectItem value="ANY">Any status</SelectItem>{["HELD", "CONFIRMED", "CANCELLED", "EXPIRED", "FAILED"].map((s) => <SelectItem key={s} value={s}>{s}</SelectItem>)}</SelectContent></Select>
        <Input placeholder="Train no." value={form.train} onChange={(e) => setForm({ ...form, train: e.target.value })} />
        <Input type="date" value={form.date} onChange={(e) => setForm({ ...form, date: e.target.value })} />
        <Select value={form.channel || "ANY"} onValueChange={(v) => setForm({ ...form, channel: any(v) })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent><SelectItem value="ANY">Any channel</SelectItem>{["web", "flood", "counter"].map((s) => <SelectItem key={s} value={s}>{s}</SelectItem>)}</SelectContent></Select>
        <Button>Search</Button>
      </form>
      <Card><CardContent>
        <Table>
          <TableHeader><TableRow>{["PNR", "User", "Train · run", "Journey", "Class", "Passengers", "Status", "Amount", "Channel", "Created"].map((h) => <TableHead key={h}>{h}</TableHead>)}</TableRow></TableHeader>
          <TableBody>
            {q.data?.map((b) => (
              <TableRow key={b.pnr} className="cursor-pointer" onClick={() => setOpen(b.pnr)}>
                <TableCell className="font-mono">{b.pnr}</TableCell><TableCell>{b.username}</TableCell><TableCell>{b.train} · {b.date}</TableCell><TableCell>{b.from}→{b.to}</TableCell>
                <TableCell>{b.class}/{b.quota}</TableCell><TableCell><div className="flex gap-1">{b.passengers.map((p) => <StatusBadge key={p.no} s={p.currentStatus} />)}</div></TableCell>
                <TableCell><StatusBadge s={b.status} /></TableCell><TableCell className="tabular">{inr(b.total)}</TableCell><TableCell>{b.channel}</TableCell><TableCell className="text-muted-foreground">{fmtDateTime(b.createdAt)}</TableCell>
              </TableRow>
            ))}
            {q.data && !q.data.length && <TableRow><TableCell colSpan={10} className="py-8 text-center text-muted-foreground">No bookings match.</TableCell></TableRow>}
          </TableBody>
        </Table>
      </CardContent></Card>
      <BookingDialog pnr={open} onClose={() => setOpen(null)} />
    </div>
  );
}

export function BookingDialog({ pnr, onClose }: { pnr: string | null; onClose: () => void }) {
  const { can } = AdminSession.use();
  const qc = useQueryClient();
  const q = useAdmin<Booking>(["booking", pnr], `/api/admin/bookings/${pnr}`, undefined, !!pnr);
  const [sel, setSel] = useState<number[]>([]);
  const [reason, setReason] = useState("");
  const [amt, setAmt] = useState("");
  const [note, setNote] = useState("");
  const b = q.data;
  const live = b && (b.status === "HELD" || b.status === "CONFIRMED");
  const done = (m: string) => { toast.success(m); setSel([]); qc.invalidateQueries({ queryKey: ["admin"] }); };
  const run = (p: Promise<unknown>, m: string) => p.then(() => done(m), (e) => toast.error((e as Error).message));
  return (
    <Dialog open={!!pnr} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="sm:max-w-3xl">
        {b && (
          <>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">PNR <span className="font-mono">{b.pnr}</span> <StatusBadge s={b.status} /> <StatusBadge s={b.paymentStatus} /></DialogTitle>
              <DialogDescription>{b.trainName} ({b.train}) · {b.class}/{b.quota} · {b.fromName} → {b.toName} · {b.departs}<br />user {b.username} ({b.userId}) · {b.channel} · total {inr(b.total)} · refunded {inr(b.refund)}{b.paymentId && ` · ${b.paymentId}`}</DialogDescription>
            </DialogHeader>
            <Table>
              <TableHeader><TableRow><TableHead /><TableHead>#</TableHead><TableHead>Name</TableHead><TableHead>Age</TableHead><TableHead>Booked</TableHead><TableHead>Current</TableHead><TableHead>Refund</TableHead></TableRow></TableHeader>
              <TableBody>
                {b.passengers.map((p) => (
                  <TableRow key={p.no}>
                    <TableCell>{live && p.currentStatus !== "CAN" && <Checkbox checked={sel.includes(p.no)} onCheckedChange={(v) => setSel(v ? [...sel, p.no] : sel.filter((x) => x !== p.no))} />}</TableCell>
                    <TableCell>{p.no}</TableCell><TableCell>{p.name}</TableCell><TableCell>{p.age} {p.gender}</TableCell>
                    <TableCell className="font-mono text-xs">{p.bookingStatus}</TableCell><TableCell><StatusBadge s={p.currentStatus} /></TableCell><TableCell>{p.refund ? inr(p.refund) : ""}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            <div className="space-y-3">
              {live && can("reservation:cancel_any") && (
                <div className="flex flex-wrap gap-2">
                  <Input className="max-w-xs" placeholder="Reason (railway-initiated → full refund)" value={reason} onChange={(e) => setReason(e.target.value)} />
                  <Button variant="destructive" onClick={() => run(adminApi(`/api/admin/bookings/${b.pnr}/cancel`, { body: { passengers: sel, reason } }), "Cancelled")}>Cancel {sel.length ? `${sel.length} passenger(s)` : "whole PNR"}</Button>
                </div>
              )}
              {b.status === "HELD" && can("reservation:confirm") && <Button onClick={() => run(adminApi(`/api/admin/bookings/${b.pnr}/confirm`, { method: "POST" }), "Force-confirmed")}>Force-confirm (counter cash)</Button>}
              {can("refund:issue") && /PAID|PARTIAL/.test(b.paymentStatus) && (
                <div className="flex flex-wrap gap-2">
                  <Input className="w-28" type="number" placeholder="₹" value={amt} onChange={(e) => setAmt(e.target.value)} />
                  <Input className="max-w-xs" placeholder="TDR / goodwill note" value={note} onChange={(e) => setNote(e.target.value)} />
                  <Button variant="outline" onClick={() => run(adminApi(`/api/admin/bookings/${b.pnr}/refund`, { body: { amount: +amt, note } }), "Refund issued")}>Issue refund</Button>
                </div>
              )}
            </div>
            <Separator />
            <ol className="max-h-48 space-y-1 overflow-y-auto font-mono text-xs">{b.history.map((h, i) => <li key={i}><span className="text-muted-foreground">{fmtDateTime(h.time)}</span> — {h.text}</li>)}</ol>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
