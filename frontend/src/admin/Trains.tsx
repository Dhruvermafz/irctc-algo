import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Badge } from "@/components/ui/badge";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api, adminApi, type Train } from "@/lib/api";
import { AdminSession } from "@/lib/session";
import { PageHeader } from "./kit";

type Row = Train & { days: string; from: string; to: string };

export default function Trains() {
  const { can } = AdminSession.use();
  const q = useQuery({ queryKey: ["trains"], queryFn: () => api<Row[]>("/api/trains") });
  const [open, setOpen] = useState(false);
  return (
    <div>
      <PageHeader title="Train catalogue" desc="All mock train definitions.">{can("train:manage") && <Button onClick={() => setOpen(true)}><Plus /> New train</Button>}</PageHeader>
      <Card><CardContent>
        <Table>
          <TableHeader><TableRow>{["No.", "Name", "Type", "Route", "Runs", "Consist", "Stops"].map((h) => <TableHead key={h}>{h}</TableHead>)}</TableRow></TableHeader>
          <TableBody>
            {q.data?.map((t) => (
              <TableRow key={t.number}>
                <TableCell className="font-mono font-medium">{t.number}</TableCell><TableCell>{t.name}</TableCell><TableCell><Badge variant="secondary">{t.type}</Badge></TableCell>
                <TableCell className="font-mono">{t.from} → {t.to}</TableCell><TableCell className="font-mono text-xs">{t.days}</TableCell>
                <TableCell>{t.coaches.map((c) => `${c.class}×${c.count}`).join("  ")}</TableCell><TableCell className="tabular">{t.stops.length}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CardContent></Card>
      <NewTrain open={open} onOpenChange={setOpen} />
    </div>
  );
}

function NewTrain({ open, onOpenChange }: { open: boolean; onOpenChange: (v: boolean) => void }) {
  const qc = useQueryClient();
  const [f, setF] = useState({ number: "", name: "", type: "Express", days: "SMTWTFS", stops: "CSMT@07:00@0\nPUNE@10:10@192\nSC@19:30@790", coaches: "3A×2\nSL×4" });
  const submit = async () => {
    try {
      const lines = f.stops.trim().split(/\n+/).map((l) => l.trim().split("@"));
      const mins = (h: string) => { const [a, b] = h.split(":").map(Number); return a * 60 + b; };
      let day = 1, prev = -1;
      const stops = lines.map(([code, hm, km], i) => {
        let t = mins(hm) + (day - 1) * 1440;
        while (t < prev) { day++; t += 1440; }
        prev = t;
        return { station: code.trim().toUpperCase(), arr: i === 0 ? "--" : hm, dep: i === lines.length - 1 ? "--" : hm, day, km: +km };
      });
      const coaches = f.coaches.trim().split(/\n+/).map((l) => { const [c, k] = l.split(/[×x*]/); return { class: c.trim().toUpperCase(), count: +k }; });
      await adminApi("/api/admin/trains", { body: { number: f.number, name: f.name, type: f.type, stops, coaches, runsOn: [...f.days].map((c) => c !== "-") } });
      toast.success(`Train ${f.number} created`);
      qc.invalidateQueries({ queryKey: ["trains"] });
      onOpenChange(false);
    } catch (e) { toast.error((e as Error).message); }
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader><DialogTitle>New train</DialogTitle><DialogDescription>Stations must exist in the catalogue; distance must increase along the route.</DialogDescription></DialogHeader>
        <div className="grid gap-3 sm:grid-cols-4">
          <div className="space-y-1.5"><Label>Number</Label><Input value={f.number} onChange={(e) => setF({ ...f, number: e.target.value })} placeholder="29999" /></div>
          <div className="space-y-1.5 sm:col-span-2"><Label>Name</Label><Input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} placeholder="Konkan Mock Express" /></div>
          <div className="space-y-1.5"><Label>Type</Label><Select value={f.type} onValueChange={(v) => setF({ ...f, type: v })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent>{["Express", "Superfast", "Premium", "Mail/Express"].map((t) => <SelectItem key={t} value={t}>{t}</SelectItem>)}</SelectContent></Select></div>
          <div className="space-y-1.5"><Label>Runs (SMTWTFS, - = off)</Label><Input value={f.days} onChange={(e) => setF({ ...f, days: e.target.value })} className="font-mono" /></div>
          <div className="space-y-1.5 sm:col-span-2"><Label>Stops · CODE@HH:MM@km</Label><Textarea rows={6} className="font-mono" value={f.stops} onChange={(e) => setF({ ...f, stops: e.target.value })} /></div>
          <div className="space-y-1.5"><Label>Coaches · CLASS×count</Label><Textarea rows={6} className="font-mono" value={f.coaches} onChange={(e) => setF({ ...f, coaches: e.target.value })} /></div>
        </div>
        <DialogFooter><Button variant="outline" onClick={() => onOpenChange(false)}>Cancel</Button><Button onClick={submit}>Create train</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
