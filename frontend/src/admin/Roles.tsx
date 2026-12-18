import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";
import { Badge } from "@/components/ui/badge";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { adminApi } from "@/lib/api";
import { AdminSession } from "@/lib/session";
import { PageHeader, useAdmin } from "./kit";

export interface RoleRow { code: string; name: string; desc: string; rank: number; system: boolean; active: boolean; perms: Record<string, boolean> }
interface Perm { code: string; desc: string; group: string }

export default function Roles() {
  const { can, user } = AdminSession.use();
  const qc = useQueryClient();
  const q = useAdmin<{ roles: RoleRow[]; permissions: Perm[]; yourRank: number }>(["roles"], "/api/admin/roles");
  const [nr, setNr] = useState({ code: "", name: "", desc: "", rank: "15" });
  if (!q.data) return null;
  const { roles, permissions, yourRank } = q.data;
  const isSuper = user?.roles.includes("SUPER_ADMIN");
  const editable = (r: RoleRow) => can("permission:assign") && r.code !== "SUPER_ADMIN" && (isSuper || r.rank < yourRank);
  const groups = [...new Set(permissions.map((p) => p.group))];
  const refresh = () => qc.invalidateQueries({ queryKey: ["admin", "roles"] });
  const toggle = (r: string, p: string, grant: boolean) => adminApi(`/api/admin/roles/${r}/perms`, { body: { perm: p, grant } }).then(() => { toast.success(`${grant ? "Granted" : "Revoked"} ${p} on ${r}`); refresh(); }, (e) => toast.error((e as Error).message));
  return (
    <div>
      <PageHeader title="Roles & permissions" desc={`You are rank ${yourRank}. You can edit roles ranked below you and only grant permissions you hold. SUPER_ADMIN is immutable.`} />
      <Card className="mb-4"><CardContent>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-80">Permission</TableHead>
              {roles.map((r) => <TableHead key={r.code} className="text-center"><div>{r.code}</div><div className="font-normal normal-case">rank {r.rank}{!r.active && " · off"}</div></TableHead>)}
            </TableRow>
          </TableHeader>
          <TableBody>
            {groups.map((g) => [
              <TableRow key={g} className="hover:bg-transparent"><TableCell colSpan={roles.length + 1} className="pt-5 text-xs font-semibold uppercase tracking-wider text-muted-foreground">{g}</TableCell></TableRow>,
              ...permissions.filter((p) => p.group === g).map((p) => (
                <TableRow key={p.code}>
                  <TableCell className="whitespace-normal"><div className="font-mono text-xs">{p.code}</div><div className="text-xs text-muted-foreground">{p.desc}</div></TableCell>
                  {roles.map((r) => <TableCell key={r.code} className="text-center"><Checkbox checked={!!r.perms[p.code]} disabled={!editable(r)} onCheckedChange={(v) => toggle(r.code, p.code, !!v)} aria-label={`${p.code} on ${r.code}`} /></TableCell>)}
                </TableRow>
              )),
            ])}
          </TableBody>
        </Table>
      </CardContent></Card>
      <div className="grid gap-4 xl:grid-cols-2">
        {can("role:create") && (
          <Card>
            <CardHeader><CardTitle className="text-sm">New custom role</CardTitle><CardDescription>Rank must be below yours.</CardDescription></CardHeader>
            <CardContent className="grid gap-2 sm:grid-cols-[1fr_1fr_80px_auto]">
              <Input placeholder="CODE" value={nr.code} onChange={(e) => setNr({ ...nr, code: e.target.value })} />
              <Input placeholder="Name" value={nr.name} onChange={(e) => setNr({ ...nr, name: e.target.value })} />
              <Input type="number" value={nr.rank} onChange={(e) => setNr({ ...nr, rank: e.target.value })} />
              <Button onClick={() => adminApi("/api/admin/roles", { body: { ...nr, rank: +nr.rank } }).then(() => { toast.success("Role created"); refresh(); setNr({ code: "", name: "", desc: "", rank: "15" }); }, (e) => toast.error((e as Error).message))}><Plus /> Create</Button>
            </CardContent>
          </Card>
        )}
        {can("role:update") && (
          <Card>
            <CardHeader><CardTitle className="text-sm">Custom roles</CardTitle></CardHeader>
            <CardContent className="space-y-2">
              {roles.filter((r) => !r.system).map((r) => (
                <label key={r.code} className="flex items-center justify-between rounded-lg border p-3 text-sm"><span><Badge variant="secondary">{r.code}</Badge> {r.name} · rank {r.rank}</span>
                  <Switch checked={r.active} onCheckedChange={(v) => adminApi(`/api/admin/roles/${r.code}/active`, { body: { active: v } }).then(refresh, (e) => toast.error((e as Error).message))} /></label>
              ))}
              {!roles.some((r) => !r.system) && <p className="text-sm text-muted-foreground">None yet.</p>}
            </CardContent>
          </Card>
        )}
      </div>
    </div>
  );
}
