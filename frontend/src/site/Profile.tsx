import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Plus, Save, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { api, type SavedPax } from "@/lib/api";
import { SiteSession } from "@/lib/session";
import { berthName, foodName } from "@/lib/format";

export default function Profile() {
  const { user } = SiteSession.use();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["master"], queryFn: () => api<SavedPax[]>("/api/me/passengers") });
  const [list, setList] = useState<SavedPax[]>([]);
  useEffect(() => { if (q.data) setList(q.data); }, [q.data]);
  const set = (i: number, p: Partial<SavedPax>) => setList((l) => l.map((x, j) => (j === i ? { ...x, ...p } : x)));
  const save = async () => {
    try {
      await api("/api/me/passengers", { method: "PUT", body: list.map((p) => ({ ...p, age: +p.age })) });
      qc.invalidateQueries({ queryKey: ["master"] });
      toast.success("Master list saved");
    } catch (e) { toast.error((e as Error).message); }
  };
  return (
    <div className="mx-auto max-w-4xl space-y-6">
      <div><h1 className="text-2xl font-semibold tracking-tight">Profile</h1><p className="text-sm text-muted-foreground">{user?.name} · @{user?.username} · {user?.email}</p></div>
      <Card>
        <CardHeader className="flex flex-row items-start justify-between">
          <div className="space-y-1"><CardTitle>Master passenger list</CardTitle><CardDescription>Save frequent travellers once and add them to any booking in one click (up to 20).</CardDescription></div>
          <Button onClick={save}><Save /> Save</Button>
        </CardHeader>
        <CardContent className="space-y-3">
          {list.map((p, i) => (
            <div key={i} className="grid gap-2 rounded-lg border p-3 sm:grid-cols-[1fr_70px_110px_130px_110px_120px_auto]">
              <Input value={p.name} placeholder="Name" onChange={(e) => set(i, { name: e.target.value })} />
              <Input type="number" value={p.age || ""} placeholder="Age" onChange={(e) => set(i, { age: +e.target.value })} />
              <Select value={p.gender} onValueChange={(v) => set(i, { gender: v })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent><SelectItem value="M">Male</SelectItem><SelectItem value="F">Female</SelectItem><SelectItem value="T">Transgender</SelectItem></SelectContent></Select>
              <Select value={p.berthPref || "NP"} onValueChange={(v) => set(i, { berthPref: v === "NP" ? "" : v })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent><SelectItem value="NP">No preference</SelectItem>{["LB", "MB", "UB", "SL", "SU", "WS", "AS"].map((b) => <SelectItem key={b} value={b}>{berthName[b]} ({b})</SelectItem>)}</SelectContent></Select>
              <Select value={p.food || "NONE"} onValueChange={(v) => set(i, { food: v === "NONE" ? "" : v })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent>{["NONE", "VEG", "NONVEG", "JAIN"].map((f) => <SelectItem key={f} value={f}>{foodName[f === "NONE" ? "" : f]}</SelectItem>)}</SelectContent></Select>
              <Input value={p.idType} placeholder="ID type" onChange={(e) => set(i, { idType: e.target.value })} />
              <Button variant="ghost" size="icon" aria-label="Remove" onClick={() => setList((l) => l.filter((_, j) => j !== i))}><Trash2 /></Button>
            </div>
          ))}
          <Button variant="outline" size="sm" disabled={list.length >= 20} onClick={() => setList((l) => [...l, { name: "", age: 0, gender: "M", berthPref: "", food: "", idType: "Aadhaar" }])}><Plus /> Add passenger</Button>
        </CardContent>
      </Card>
    </div>
  );
}
