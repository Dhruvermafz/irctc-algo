import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { CheckCircle2, FileWarning, OctagonX, ShieldCheck, Wrench } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { adminApi } from "@/lib/api";
import { AdminSession } from "@/lib/session";
import { num } from "@/lib/format";
import { PageHeader, useAdmin } from "./kit";

interface Ev { seq: number; time: string; kind: string; actor: string; subject: string; data?: Record<string, unknown>; prev: string; hash: string }
interface Verify { ok: boolean; checked: number; firstSeq: number; lastSeq: number; brokenAtSeq?: number; reason?: string }
const KINDS = ["booking.", "payment.", "pax.", "run.", "rbac.", "user.", "auth.", "tdr.", "refund.", "system.", "flood.", "ledger.", "audit."];

export default function Ledger() {
  const { can } = AdminSession.use();
  const qc = useQueryClient();
  const [kind, setKind] = useState("");
  const [subj, setSubj] = useState("");
  const [v, setV] = useState<Verify | null>(null);
  const [tamper, setTamper] = useState(false);
  const q = useAdmin<{ events: Ev[]; stats: { total: number; retained: number; head: string } }>(["ledger", kind, subj], `/api/admin/ledger?kind=${encodeURIComponent(kind)}&q=${encodeURIComponent(subj)}&limit=400`);
  const verify = async () => setV(await adminApi<Verify>("/api/admin/ledger/verify"));
  return (
    <div>
      <PageHeader title="Ledger & audit trail" desc={q.data ? `${num(q.data.stats.total)} events · ${num(q.data.stats.retained)} retained · head ${q.data.stats.head.slice(0, 16)}…` : "Hash-chained event journal"}>
        {can("ledger:verify") && <Button onClick={verify}><ShieldCheck /> Verify chain</Button>}
        {can("system:manage") && <Button variant="outline" onClick={() => setTamper(true)}><FileWarning /> Tamper demo</Button>}
        {can("system:manage") && <Button variant="ghost" onClick={() => adminApi("/api/admin/ledger/repair", { method: "POST" }).then(() => { toast("Chain re-hashed (repair is itself logged)"); setV(null); qc.invalidateQueries({ queryKey: ["admin", "ledger"] }); })}><Wrench /> Repair</Button>}
      </PageHeader>
      {v && (
        <Alert variant={v.ok ? "success" : "destructive"} className="mb-4">
          {v.ok ? <CheckCircle2 /> : <OctagonX />}
          <AlertTitle>{v.ok ? "Chain intact" : `Chain broken at event #${v.brokenAtSeq}`}</AlertTitle>
          <AlertDescription>{v.ok ? `${num(v.checked)} events (#${v.firstSeq}–#${v.lastSeq}) re-hashed and linked.` : v.reason}</AlertDescription>
        </Alert>
      )}
      <div className="mb-4 flex flex-wrap gap-2">
        <Select value={kind || "ALL"} onValueChange={(x) => setKind(x === "ALL" ? "" : x)}><SelectTrigger className="w-44"><SelectValue /></SelectTrigger><SelectContent><SelectItem value="ALL">All kinds</SelectItem>{KINDS.map((k) => <SelectItem key={k} value={k}>{k}*</SelectItem>)}</SelectContent></Select>
        <Input className="w-72" placeholder="Exact subject or actor (PNR, username, train/date)" value={subj} onChange={(e) => setSubj(e.target.value)} />
      </div>
      <Card><CardContent>
        <Table>
          <TableHeader><TableRow>{["#", "Time", "Kind", "Actor", "Subject", "Data", "Hash"].map((h) => <TableHead key={h}>{h}</TableHead>)}</TableRow></TableHeader>
          <TableBody>
            {q.data?.events.map((e) => (
              <TableRow key={e.seq}>
                <TableCell className="tabular text-muted-foreground">{e.seq}</TableCell><TableCell className="text-muted-foreground">{new Date(e.time).toLocaleTimeString()}</TableCell>
                <TableCell className="font-mono text-xs">{e.kind}</TableCell><TableCell>{e.actor}</TableCell><TableCell className="font-mono text-xs">{e.subject}</TableCell>
                <TableCell className="max-w-md truncate font-mono text-xs text-muted-foreground">{e.data ? JSON.stringify(e.data) : ""}</TableCell>
                <TableCell className="font-mono text-xs text-muted-foreground" title={`prev ${e.prev}`}>{e.hash.slice(0, 10)}…</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CardContent></Card>
      <Dialog open={tamper} onOpenChange={setTamper}>
        <DialogContent>
          <DialogHeader><DialogTitle>Tamper with history?</DialogTitle><DialogDescription>This silently edits one past event without re-hashing it, so you can watch verification catch it. Use Repair afterwards.</DialogDescription></DialogHeader>
          <DialogFooter><Button variant="outline" onClick={() => setTamper(false)}>Back</Button>
            <Button variant="destructive" onClick={async () => { const r = await adminApi<{ editedSeq: number }>("/api/admin/ledger/tamper-demo", { method: "POST" }); toast(`Edited event #${r.editedSeq}. Now verify.`); setTamper(false); qc.invalidateQueries({ queryKey: ["admin", "ledger"] }); }}>Edit an event</Button></DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
