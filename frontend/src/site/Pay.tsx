import { useEffect, useState } from "react";
import { Navigate, useNavigate, useParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { CreditCard, Landmark, Smartphone, TimerReset, Wallet, XCircle, CheckCircle2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { StatusBadge } from "@/components/status-badge";
import { api, type Booking } from "@/lib/api";
import { inr } from "@/lib/format";
import { cn } from "@/lib/utils";
import { Stepper } from "./Passengers";

const METHODS = [
  { v: "UPI", t: "UPI", d: "Any UPI app", I: Smartphone },
  { v: "CARD", t: "Card", d: "Debit / credit", I: CreditCard },
  { v: "NETBANKING", t: "Net banking", d: "All banks", I: Landmark },
  { v: "WALLET", t: "Wallet", d: "RailSutra wallet", I: Wallet },
];

export function useCountdown(until?: string) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => { const t = setInterval(() => setNow(Date.now()), 500); return () => clearInterval(t); }, []);
  if (!until) return 0;
  return Math.max(0, Math.round((new Date(until).getTime() - now) / 1000));
}

export default function Pay() {
  const { pnr } = useParams();
  const nav = useNavigate();
  const q = useQuery({ queryKey: ["booking", pnr], queryFn: () => api<Booking>(`/api/bookings/${pnr}`) });
  const [method, setMethod] = useState("UPI");
  const [busy, setBusy] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const left = useCountdown(q.data?.holdExpiresAt);
  if (q.isLoading) return <Skeleton className="h-96" />;
  const b = q.data;
  if (!b) return <Alert variant="destructive"><AlertDescription>{(q.error as Error)?.message}</AlertDescription></Alert>;
  if (b.status !== "HELD") return <Navigate to={`/ticket/${b.pnr}`} replace />;

  const pay = async (outcome: "success" | "fail") => {
    setBusy(outcome);
    setErr(null);
    try {
      await api(`/api/bookings/${pnr}/pay`, { body: { outcome, method } });
      nav(`/ticket/${pnr}`);
    } catch (e) { setErr((e as Error).message); } finally { setBusy(null); }
  };
  const pct = Math.min(100, (left / Math.max(1, (new Date(b.holdExpiresAt).getTime() - new Date(b.createdAt).getTime()) / 1000)) * 100);

  return (
    <div>
      <Stepper step={2} />
      <div className="grid gap-6 lg:grid-cols-[1fr_360px]">
        <div className="space-y-5">
          <Card>
            <CardHeader><CardTitle>Your berths are allotted</CardTitle><CardDescription>PNR {b.pnr} · {b.trainName} ({b.train}) · {b.class} · {b.from} → {b.to} · {b.departs}</CardDescription></CardHeader>
            <CardContent>
              <Table>
                <TableHeader><TableRow><TableHead>#</TableHead><TableHead>Passenger</TableHead><TableHead>Age</TableHead><TableHead>Status</TableHead></TableRow></TableHeader>
                <TableBody>
                  {b.passengers.map((p) => (
                    <TableRow key={p.no}><TableCell>{p.no}</TableCell><TableCell className="font-medium">{p.name}</TableCell><TableCell>{p.age} {p.gender}</TableCell><TableCell><StatusBadge s={p.currentStatus} /></TableCell></TableRow>
                  ))}
                </TableBody>
              </Table>
              {b.passengers.some((p) => !p.currentStatus.startsWith("CNF")) && <p className="mt-3 text-xs text-muted-foreground">Waitlisted and RAC passengers move up automatically when others cancel.</p>}
            </CardContent>
          </Card>
          <Card>
            <CardHeader><CardTitle>Simulated payment</CardTitle><CardDescription>No money moves and no card or bank details are asked for. Pick an outcome to test both paths.</CardDescription></CardHeader>
            <CardContent className="space-y-5">
              <RadioGroup value={method} onValueChange={setMethod} className="grid grid-cols-2 gap-3 md:grid-cols-4">
                {METHODS.map(({ v, t, d, I }) => (
                  <label key={v} className={cn("flex cursor-pointer flex-col gap-2 rounded-lg border p-3 transition", method === v && "border-primary ring-1 ring-primary")}>
                    <span className="flex items-center justify-between"><I className="size-5 text-primary" /><RadioGroupItem value={v} /></span>
                    <span className="text-sm font-medium">{t}</span><span className="text-xs text-muted-foreground">{d}</span>
                  </label>
                ))}
              </RadioGroup>
              {err && <Alert variant="destructive"><AlertDescription>{err}</AlertDescription></Alert>}
              <div className="flex flex-wrap gap-3">
                <Button size="lg" variant="brand" disabled={!!busy || left === 0} onClick={() => pay("success")}><CheckCircle2 /> {busy === "success" ? "Processing…" : `Pay ${inr(b.total)} (simulate success)`}</Button>
                <Button size="lg" variant="outline" disabled={!!busy || left === 0} onClick={() => pay("fail")}><XCircle /> Simulate failure</Button>
              </div>
            </CardContent>
          </Card>
        </div>
        <aside className="space-y-4 lg:sticky lg:top-24 lg:self-start">
          <Card>
            <CardContent className="space-y-3 text-center">
              <TimerReset className="mx-auto size-6 text-brand" />
              <div className="text-sm text-muted-foreground">Hold expires in</div>
              <div className={cn("text-4xl font-semibold tabular", left < 60 && "text-destructive")}>{left === 0 ? "Expired" : `${String(Math.floor(left / 60)).padStart(2, "0")}:${String(left % 60).padStart(2, "0")}`}</div>
              <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className="h-full bg-brand transition-all" style={{ width: `${pct}%` }} /></div>
              <p className="text-xs text-muted-foreground">If the hold lapses, the berths return to the pool and the next waitlisted passenger is promoted.</p>
            </CardContent>
          </Card>
          <Card>
            <CardContent className="space-y-2 text-sm tabular">
              <Row l={`Ticket fare × ${b.passengers.length}`} v={inr(b.farePerPassenger.total * b.passengers.length)} />
              {b.insurance > 0 && <Row l="Travel insurance" v={inr(b.insurance)} />}
              <div className="flex justify-between border-t pt-2 text-base font-semibold"><span>Amount payable</span><span>{inr(b.total)}</span></div>
            </CardContent>
          </Card>
        </aside>
      </div>
    </div>
  );
}
const Row = ({ l, v }: { l: string; v: string }) => <div className="flex justify-between"><span className="text-muted-foreground">{l}</span><span>{v}</span></div>;
