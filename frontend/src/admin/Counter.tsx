import { useState } from "react";
import { toast } from "sonner";
import { Plus, Search, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { StationPicker } from "@/components/station-picker";
import { adminApi, api, type Booking, type SearchResult } from "@/lib/api";
import { useMeta } from "@/lib/session";
import { addDays, inr, uuid } from "@/lib/format";
import { cn } from "@/lib/utils";
import { BookingDialog } from "./Bookings";
import { PageHeader } from "./kit";

export default function Counter() {
  const { data: m } = useMeta();
  const [from, setFrom] = useState("NDLS");
  const [to, setTo] = useState("HWH");
  const [date, setDate] = useState("");
  const [quota, setQuota] = useState("GN");
  const [res, setRes] = useState<SearchResult[] | null>(null);
  const [pick, setPick] = useState<{ train: string; date: string; class: string; label: string } | null>(null);
  const [pax, setPax] = useState([{ name: "", age: "", gender: "M" }]);
  const [done, setDone] = useState<string | null>(null);
  if (!m) return null;
  const d = date || addDays(m.today, 1);
  const search = async () => { setPick(null); setRes((await api<{ results: SearchResult[] }>(`/api/search?from=${from}&to=${to}&date=${d}&quota=${quota}`)).results); };
  const book = async () => {
    try {
      const b = await adminApi<Booking>("/api/admin/counter-booking", { headers: { "Idempotency-Key": uuid() }, body: { ...pick, from, to, quota, mobile: "9000000000", passengers: pax.map((p) => ({ ...p, age: +p.age })) } });
      toast.success(`PNR ${b.pnr} confirmed against cash`);
      setDone(b.pnr);
      setPax([{ name: "", age: "", gender: "M" }]);
    } catch (e) { toast.error((e as Error).message); }
  };
  return (
    <div>
      <PageHeader title="Counter booking" desc="Book for a walk-in passenger. The ticket is confirmed immediately against cash." />
      <div className="grid gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader><CardTitle className="text-sm">1 · Find a train</CardTitle></CardHeader>
          <CardContent className="space-y-3">
            <div className="grid gap-2 sm:grid-cols-2"><StationPicker label="From" stations={m.stations} value={from} onChange={setFrom} /><StationPicker label="To" stations={m.stations} value={to} onChange={setTo} /></div>
            <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]">
              <Input type="date" value={d} onChange={(e) => setDate(e.target.value)} />
              <Select value={quota} onValueChange={setQuota}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent>{m.quotas.map((q) => <SelectItem key={q.code} value={q.code}>{q.name}</SelectItem>)}</SelectContent></Select>
              <Button onClick={search}><Search /> Search</Button>
            </div>
            {res?.map((r) => (
              <div key={r.train.number} className="rounded-lg border p-3">
                <div className="mb-2 text-sm"><b className="font-mono">{r.train.number}</b> {r.train.name} <span className="text-muted-foreground">· {r.depTime} → {r.arrTime}</span></div>
                <div className="flex flex-wrap gap-1.5">
                  {r.availability.map((a) => (
                    <Button key={a.class} size="sm" variant="outline" disabled={!a.bookable}
                      className={cn(pick?.train === r.train.number && pick.class === a.class && "ring-2 ring-primary")}
                      onClick={() => setPick({ train: r.train.number, date: r.runDate, class: a.class, label: `${r.train.number} ${a.class} · ${a.status} · ${inr(a.fare.total)}` })}>
                      {a.class} · {a.status}
                    </Button>
                  ))}
                </div>
              </div>
            ))}
            {res && !res.length && <p className="text-sm text-muted-foreground">No trains.</p>}
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle className="text-sm">2 · Passengers</CardTitle><CardDescription>{pick ? pick.label : "Pick a class on the left."}</CardDescription></CardHeader>
          <CardContent className="space-y-3">
            {pax.map((p, i) => (
              <div key={i} className="grid grid-cols-[1fr_80px_110px_auto] gap-2">
                <Input placeholder="Name" value={p.name} onChange={(e) => setPax(pax.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))} />
                <Input placeholder="Age" type="number" value={p.age} onChange={(e) => setPax(pax.map((x, j) => (j === i ? { ...x, age: e.target.value } : x)))} />
                <Select value={p.gender} onValueChange={(v) => setPax(pax.map((x, j) => (j === i ? { ...x, gender: v } : x)))}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent><SelectItem value="M">Male</SelectItem><SelectItem value="F">Female</SelectItem><SelectItem value="T">Trans</SelectItem></SelectContent></Select>
                <Button variant="ghost" size="icon" disabled={pax.length === 1} onClick={() => setPax(pax.filter((_, j) => j !== i))}><Trash2 /></Button>
              </div>
            ))}
            <div className="flex gap-2">
              <Button variant="outline" size="sm" onClick={() => setPax([...pax, { name: "", age: "", gender: "M" }])} disabled={pax.length >= 6}><Plus /> Passenger</Button>
              <Button size="sm" disabled={!pick || pax.some((p) => !p.name || !p.age)} onClick={book}>Book & collect cash</Button>
            </div>
            <Label className="text-xs font-normal text-muted-foreground">Counter bookings skip the per-user rate limit and are logged under your name.</Label>
          </CardContent>
        </Card>
      </div>
      <BookingDialog pnr={done} onClose={() => setDone(null)} />
    </div>
  );
}
