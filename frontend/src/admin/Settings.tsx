import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Save } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { adminApi } from "@/lib/api";
import { AdminSession } from "@/lib/session";
import { PageHeader, useAdmin } from "./kit";

interface S { bookingOpen: boolean; tatkalOpen: boolean; maintenance: boolean; announcement: string; holdTtlSeconds: number; rateLimitPerMin: number; wlLimit: number; maxPassengers: number; arpDays: number; fraudThreshold: number }

export default function Settings() {
  const { can } = AdminSession.use();
  const qc = useQueryClient();
  const q = useAdmin<S>(["settings"], "/api/admin/settings");
  const [s, setS] = useState<S | null>(null);
  useEffect(() => { if (q.data) setS(q.data); }, [q.data]);
  if (!s) return null;
  const sys = can("system:manage"), quota = can("quota:manage");
  const save = async () => {
    try {
      await adminApi("/api/admin/settings", { method: "PUT", body: s });
      toast.success("Settings saved");
      qc.invalidateQueries({ queryKey: ["admin", "settings"] });
      qc.invalidateQueries({ queryKey: ["meta"] });
    } catch (e) { toast.error((e as Error).message); }
  };
  const sw = (k: keyof S, t: string, d: string, allowed: boolean) => (
    <label className="flex items-start justify-between gap-4 rounded-lg border p-4">
      <span><span className="block text-sm font-medium">{t}</span><span className="text-xs text-muted-foreground">{d}</span></span>
      <Switch checked={s[k] as boolean} disabled={!allowed} onCheckedChange={(v) => setS({ ...s, [k]: v })} />
    </label>
  );
  const nf = (k: keyof S, t: string, allowed: boolean) => (
    <div className="space-y-1.5"><Label className="text-xs text-muted-foreground">{t}</Label><Input type="number" value={s[k] as number} disabled={!allowed} onChange={(e) => setS({ ...s, [k]: +e.target.value })} /></div>
  );
  return (
    <div>
      <PageHeader title="Quotas & settings" desc={sys ? "Full control (system:manage)." : quota ? "You can change Tatkal and waitlist settings (quota:manage)." : "Read-only."}>
        {(sys || quota) && <Button onClick={save}><Save /> Save changes</Button>}
      </PageHeader>
      <div className="grid gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader><CardTitle className="text-sm">Booking windows</CardTitle></CardHeader>
          <CardContent className="space-y-3">
            {sw("bookingOpen", "Booking window open", "When off, all new bookings are refused.", sys)}
            {sw("tatkalOpen", "Tatkal window open", "TQ quota bookable only while on.", sys || quota)}
            {sw("maintenance", "Maintenance mode", "Banner on the site; bookings return 503.", sys)}
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle className="text-sm">Limits</CardTitle></CardHeader>
          <CardContent className="grid grid-cols-2 gap-3">
            {nf("holdTtlSeconds", "Seat hold (seconds)", sys)}
            {nf("wlLimit", "Waitlist limit / class", sys || quota)}
            {nf("maxPassengers", "Max passengers / PNR", sys)}
            {nf("arpDays", "Advance reservation days", sys)}
            {nf("rateLimitPerMin", "Bookings / min / user", sys)}
            {nf("fraudThreshold", "Fraud flag (bookings / 10 min)", sys)}
          </CardContent>
        </Card>
        <Card className="xl:col-span-2">
          <CardHeader><CardTitle className="text-sm">Site announcement</CardTitle><CardDescription>Shown under the passenger site header.</CardDescription></CardHeader>
          <CardContent><Textarea value={s.announcement} disabled={!sys} onChange={(e) => setS({ ...s, announcement: e.target.value })} /></CardContent>
        </Card>
        <Card className="xl:col-span-2">
          <CardHeader><CardTitle className="text-sm">Quota rules (built in)</CardTitle></CardHeader>
          <CardContent>
            <Table>
              <TableHeader><TableRow><TableHead>Quota</TableHead><TableHead>Berths it may use</TableHead><TableHead>Rules</TableHead></TableRow></TableHeader>
              <TableBody>
                {[
                  ["GN · General", "GN-labelled berths", "Up to max passengers; concessions allowed"],
                  ["TQ · Tatkal", "Every 4th berth", "Window must be open · max 4 pax · surcharge · CNF not refundable"],
                  ["LD · Ladies", "S1/B1 berths 9–14, then GN", "Female passengers only"],
                  ["SS · Senior", "2 lower berths per coach, then GN", "60+ or women 45+"],
                  ["RAC", "Side-lower berths, 2 passengers each", "Filled after CNF; promoted automatically"],
                ].map((r) => <TableRow key={r[0]}>{r.map((c) => <TableCell key={c} className="whitespace-normal">{c}</TableCell>)}</TableRow>)}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
