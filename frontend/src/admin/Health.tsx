import { useState } from "react";
import { CheckCircle2, OctagonX, ScanSearch } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { adminApi } from "@/lib/api";
import { num } from "@/lib/format";
import { PageHeader, Stat, Stats, useAdmin } from "./kit";

interface H { goroutines: number; heapMB: number; sysMB: number; gcCycles: number; actors: number; deepestInbox: number; cpus: number; goVersion: string; uptimeSec: number; sessions: number; ledger: { total: number; retained: number; subscribers: number } }
export interface AuditResult { ok: boolean; runs: number; berths: number; activePassengers: number; violations: string[]; tookMs: number }

export function AuditButton() {
  const [a, setA] = useState<AuditResult | null>(null);
  const [busy, setBusy] = useState(false);
  return (
    <div className="space-y-3">
      <Button disabled={busy} onClick={async () => { setBusy(true); try { setA(await adminApi<AuditResult>("/api/admin/audit/invariant", { method: "POST" })); } finally { setBusy(false); } }}><ScanSearch /> {busy ? "Auditing…" : "Run full audit"}</Button>
      {a && (
        <Alert variant={a.ok ? "success" : "destructive"}>
          {a.ok ? <CheckCircle2 /> : <OctagonX />}
          <AlertTitle>{a.ok ? "No double bookings, no bitmap drift" : "Violations found"}</AlertTitle>
          <AlertDescription>{num(a.activePassengers)} passengers · {num(a.berths)} berths · {a.runs} runs · {a.tookMs} ms {a.violations.join(" · ")}</AlertDescription>
        </Alert>
      )}
    </div>
  );
}

export default function Health() {
  const { data: h } = useAdmin<H>(["health"], "/api/admin/health", 2000);
  return (
    <div>
      <PageHeader title="System health" desc="Go runtime and actor stats, refreshed every 2 s." />
      <Stats>
        <Stat k="Goroutines" v={num(h?.goroutines)} />
        <Stat k="Heap" v={`${h?.heapMB.toFixed(1) ?? "–"} MB`} sub={`${h?.sysMB.toFixed(0) ?? "–"} MB from OS`} />
        <Stat k="GC cycles" v={num(h?.gcCycles)} />
        <Stat k="Train-run actors" v={num(h?.actors)} sub={`deepest inbox ${h?.deepestInbox ?? 0}`} />
        <Stat k="Ledger events" v={num(h?.ledger.total)} sub={`${num(h?.ledger.retained)} retained · ${h?.ledger.subscribers ?? 0} SSE`} />
        <Stat k="Uptime" v={`${Math.floor((h?.uptimeSec ?? 0) / 60)} min`} sub={`${h?.cpus ?? "–"} CPUs · ${h?.goVersion ?? ""}`} />
      </Stats>
      <Card>
        <CardHeader><CardTitle className="text-sm">Invariant auditor</CardTitle><CardDescription>Rebuilds every berth's segment bitmap from passenger records across all train runs and compares with the live state.</CardDescription></CardHeader>
        <CardContent><AuditButton /></CardContent>
      </Card>
    </div>
  );
}
