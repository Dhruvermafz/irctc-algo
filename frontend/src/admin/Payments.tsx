import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { StatusBadge } from "@/components/status-badge";
import { adminApi, type TDR } from "@/lib/api";
import { AdminSession } from "@/lib/session";
import { fmtDateTime, inr, num } from "@/lib/format";
import { BookingDialog } from "./Bookings";
import { PageHeader, Stat, Stats, useAdmin } from "./kit";

interface Pay { id: string; pnr: string; user: string; amount: number; status: string; method: string; time: string; refund: number; channel: string }

export default function Payments() {
  const { can } = AdminSession.use();
  const [status, setStatus] = useState("");
  const [open, setOpen] = useState<string | null>(null);
  const p = useAdmin<{ payments: Pay[]; summary: Record<string, number> }>(["payments", status], `/api/admin/payments?status=${status}`, 5000);
  const tdrs = useAdmin<TDR[]>(["tdrs"], "/api/admin/tdrs", 5000);
  const s = p.data?.summary ?? {};
  const pending = tdrs.data?.filter((t) => t.status === "PENDING").length ?? 0;
  return (
    <div>
      <PageHeader title="Payments, refunds & TDR" desc="Simulated gateway reconciliation and the refunds desk." />
      <Stats>
        <Stat k="Captured" v={num(s.captured)} /><Stat k="Failed" v={num(s.failed)} /><Stat k="Gross (mock)" v={inr(s.revenue)} />
        <Stat k="Refunded" v={inr(s.refunds)} /><Stat k="Net" v={inr(s.net)} /><Stat k="TDRs pending" v={pending} />
      </Stats>
      <Tabs defaultValue="payments">
        <TabsList><TabsTrigger value="payments">Payment intents</TabsTrigger><TabsTrigger value="tdr">TDR queue {pending > 0 && <Badge variant="warning">{pending}</Badge>}</TabsTrigger></TabsList>
        <TabsContent value="payments">
          <Card><CardContent className="space-y-3">
            <Select value={status || "ANY"} onValueChange={(v) => setStatus(v === "ANY" ? "" : v)}><SelectTrigger className="w-44"><SelectValue /></SelectTrigger><SelectContent><SelectItem value="ANY">All statuses</SelectItem>{["CAPTURED", "FAILED", "REFUNDED"].map((x) => <SelectItem key={x} value={x}>{x}</SelectItem>)}</SelectContent></Select>
            <Table>
              <TableHeader><TableRow>{["Payment ID", "PNR", "User", "Amount", "Refund", "Status", "Method", "Channel", "Time"].map((h) => <TableHead key={h}>{h}</TableHead>)}</TableRow></TableHeader>
              <TableBody>
                {p.data?.payments.map((x) => (
                  <TableRow key={x.id + x.pnr} className={can("reservation:view_any") ? "cursor-pointer" : ""} onClick={() => can("reservation:view_any") && setOpen(x.pnr)}>
                    <TableCell className="font-mono text-xs">{x.id}</TableCell><TableCell className="font-mono">{x.pnr}</TableCell><TableCell>{x.user}</TableCell>
                    <TableCell className="tabular">{inr(x.amount)}</TableCell><TableCell className="tabular">{x.refund ? inr(x.refund) : ""}</TableCell><TableCell><StatusBadge s={x.status} /></TableCell>
                    <TableCell>{x.method}</TableCell><TableCell>{x.channel}</TableCell><TableCell className="text-muted-foreground">{fmtDateTime(x.time)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent></Card>
        </TabsContent>
        <TabsContent value="tdr">
          <Card><CardContent>
            <Table>
              <TableHeader><TableRow>{["TDR", "PNR", "User", "Reason", "Filed", "Status", "Action"].map((h) => <TableHead key={h}>{h}</TableHead>)}</TableRow></TableHeader>
              <TableBody>
                {tdrs.data?.map((t) => <TdrRow key={t.id} t={t} canResolve={can("refund:issue")} onOpen={() => can("reservation:view_any") && setOpen(t.pnr)} />)}
                {tdrs.data && !tdrs.data.length && <TableRow><TableCell colSpan={7} className="py-8 text-center text-muted-foreground">No TDRs filed yet. Passengers file them from their e-ticket.</TableCell></TableRow>}
              </TableBody>
            </Table>
          </CardContent></Card>
        </TabsContent>
      </Tabs>
      <BookingDialog pnr={open} onClose={() => setOpen(null)} />
    </div>
  );
}

function TdrRow({ t, canResolve, onOpen }: { t: TDR; canResolve: boolean; onOpen: () => void }) {
  const qc = useQueryClient();
  const [amt, setAmt] = useState("");
  const [note, setNote] = useState("");
  const resolve = (approve: boolean) =>
    adminApi(`/api/admin/tdrs/${t.id}/resolve`, { body: { approve, amount: +amt, note } }).then(
      () => { toast.success(approve ? "TDR approved and refunded" : "TDR rejected"); qc.invalidateQueries({ queryKey: ["admin"] }); },
      (e) => toast.error((e as Error).message),
    );
  return (
    <TableRow>
      <TableCell className="font-mono">{t.id}</TableCell>
      <TableCell><button className="font-mono text-primary" onClick={onOpen}>{t.pnr}</button></TableCell>
      <TableCell>{t.username}</TableCell>
      <TableCell className="max-w-xs whitespace-normal">{t.reason}{t.detail && <div className="text-xs text-muted-foreground">{t.detail}</div>}</TableCell>
      <TableCell className="text-muted-foreground">{fmtDateTime(t.filed)}</TableCell>
      <TableCell><Badge variant={t.status === "APPROVED" ? "success" : t.status === "REJECTED" ? "destructive" : "warning"}>{t.status}</Badge>{t.amount > 0 && <div className="text-xs">{inr(t.amount)}</div>}</TableCell>
      <TableCell>
        {t.status === "PENDING" && canResolve ? (
          <div className="flex gap-1">
            <Input className="h-8 w-20" type="number" placeholder="₹" value={amt} onChange={(e) => setAmt(e.target.value)} />
            <Input className="h-8 w-32" placeholder="note" value={note} onChange={(e) => setNote(e.target.value)} />
            <Button size="sm" disabled={!amt} onClick={() => resolve(true)}>Approve</Button>
            <Button size="sm" variant="outline" onClick={() => resolve(false)}>Reject</Button>
          </div>
        ) : <span className="text-xs text-muted-foreground">{t.resolvedBy && `by ${t.resolvedBy}`} {t.note}</span>}
      </TableCell>
    </TableRow>
  );
}
