import { useState } from "react";
import { Link } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { ArrowRight, Search } from "lucide-react";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Badge } from "@/components/ui/badge";
import { StatusBadge } from "@/components/status-badge";
import { api, type Booking, type TDR } from "@/lib/api";
import { fmtDateTime, inr } from "@/lib/format";

type Tab = "upcoming" | "completed" | "cancelled" | "all";

export default function Transactions() {
  const q = useQuery({ queryKey: ["mybookings"], queryFn: () => api<Booking[]>("/api/bookings") });
  const tdrs = useQuery({ queryKey: ["tdrs"], queryFn: () => api<TDR[]>("/api/tdrs") });
  const [tab, setTab] = useState<Tab>("upcoming");
  const [text, setText] = useState("");
  const [order, setOrder] = useState("journey");
  const now = Date.now();
  const all = q.data ?? [];
  const bucket = (b: Booking): Tab => (["CANCELLED", "EXPIRED", "FAILED"].includes(b.status) ? "cancelled" : new Date(b.arrivesAt).getTime() < now ? "completed" : "upcoming");
  const counts = { upcoming: 0, completed: 0, cancelled: 0, all: all.length } as Record<Tab, number>;
  all.forEach((b) => counts[bucket(b)]++);
  const list = all
    .filter((b) => tab === "all" || bucket(b) === tab)
    .filter((b) => !text || (b.pnr + b.trainName + b.train + b.from + b.to + b.passengers.map((p) => p.name).join(" ")).toLowerCase().includes(text.toLowerCase()))
    .sort((a, b) => order === "journey" ? (tab === "completed" ? b.departsAt.localeCompare(a.departsAt) : a.departsAt.localeCompare(b.departsAt)) : b.createdAt.localeCompare(a.createdAt));

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div><h1 className="text-2xl font-semibold tracking-tight">My bookings</h1><p className="text-sm text-muted-foreground">Tickets, cancellations and refunds in one place.</p></div>
        <div className="flex gap-2">
          <div className="relative"><Search className="absolute top-2.5 left-2.5 size-4 text-muted-foreground" /><Input className="w-56 pl-8" placeholder="PNR, train or name" value={text} onChange={(e) => setText(e.target.value)} /></div>
          <Select value={order} onValueChange={setOrder}>
            <SelectTrigger className="w-40"><SelectValue /></SelectTrigger>
            <SelectContent><SelectItem value="journey">By journey date</SelectItem><SelectItem value="booking">By booking date</SelectItem></SelectContent>
          </Select>
        </div>
      </div>
      <Tabs value={tab} onValueChange={(v) => setTab(v as Tab)}>
        <TabsList>
          {(["upcoming", "completed", "cancelled", "all"] as Tab[]).map((t) => <TabsTrigger key={t} value={t} className="capitalize">{t} <span className="text-xs text-muted-foreground">{counts[t]}</span></TabsTrigger>)}
        </TabsList>
      </Tabs>
      <div className="space-y-3">
        {q.isLoading && [0, 1].map((i) => <Skeleton key={i} className="h-28" />)}
        {!q.isLoading && !list.length && <Card className="items-center py-10 text-sm text-muted-foreground">Nothing here yet. <Link to="/" className="text-primary">Book a ticket</Link></Card>}
        {list.map((b) => (
          <Link key={b.pnr} to={`/ticket/${b.pnr}`} className="block">
            <Card className="gap-3 py-4 transition hover:border-ring/50 hover:shadow-sm">
              <CardContent className="grid items-center gap-4 md:grid-cols-[1.3fr_1.2fr_1fr_auto]">
                <div>
                  <div className="font-medium">{b.trainName} <span className="font-mono text-sm text-muted-foreground">{b.train}</span></div>
                  <div className="font-mono text-xs text-muted-foreground">PNR {b.pnr} · {b.class}/{b.quota}</div>
                </div>
                <div className="text-sm">
                  <div className="flex items-center gap-2 font-medium">{b.from} <ArrowRight className="size-3.5 text-muted-foreground" /> {b.to}</div>
                  <div className="text-muted-foreground">{b.departs}</div>
                </div>
                <div className="flex flex-wrap gap-1">{b.passengers.map((p) => <StatusBadge key={p.no} s={p.currentStatus} />)}</div>
                <div className="text-right">
                  <StatusBadge s={b.status} />
                  <div className="mt-1 text-sm font-semibold tabular">{inr(b.total)}</div>
                  {b.refund > 0 && <div className="text-xs text-success">refund {inr(b.refund)}</div>}
                </div>
              </CardContent>
            </Card>
          </Link>
        ))}
      </div>
      {!!tdrs.data?.length && (
        <Card>
          <CardHeader><CardTitle className="text-base">TDR history</CardTitle></CardHeader>
          <CardContent className="space-y-2">
            {tdrs.data.map((t) => (
              <div key={t.id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3 text-sm">
                <div><span className="font-mono">{t.id}</span> · PNR <Link className="font-mono text-primary" to={`/ticket/${t.pnr}`}>{t.pnr}</Link><div className="text-muted-foreground">{t.reason}</div></div>
                <div className="text-right"><Badge variant={t.status === "APPROVED" ? "success" : t.status === "REJECTED" ? "destructive" : "warning"}>{t.status}</Badge><div className="text-xs text-muted-foreground">{fmtDateTime(t.filed)}{t.amount > 0 && ` · ${inr(t.amount)}`}</div></div>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
