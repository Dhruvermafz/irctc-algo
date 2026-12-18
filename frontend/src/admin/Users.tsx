import { useState } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Plus, Search, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Badge } from "@/components/ui/badge";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { adminApi, type User } from "@/lib/api";
import { AdminSession } from "@/lib/session";
import { fmtDateTime } from "@/lib/format";
import { PageHeader, useAdmin } from "./kit";
import type { RoleRow } from "./Roles";

type Row = User & { rank: number; pnrs: number };

export default function UsersPage() {
  const { can, user: me } = AdminSession.use();
  const qc = useQueryClient();
  const [text, setText] = useState("");
  const [creating, setCreating] = useState(false);
  const users = useAdmin<Row[]>(["users", text], `/api/admin/users?q=${encodeURIComponent(text)}`);
  const roles = useAdmin<{ roles: RoleRow[] }>(["roles"], "/api/admin/roles", undefined, can("role:view"));
  const run = (p: Promise<unknown>, m: string) => p.then(() => { toast.success(m); qc.invalidateQueries({ queryKey: ["admin", "users"] }); }, (e) => toast.error((e as Error).message));
  return (
    <div>
      <PageHeader title="Users" desc="You can act only on users ranked below you; the server enforces this.">
        <div className="relative"><Search className="absolute top-2.5 left-2.5 size-4 text-muted-foreground" /><Input className="w-60 pl-8" placeholder="Search users" value={text} onChange={(e) => setText(e.target.value)} /></div>
        {can("user:create") && <Button onClick={() => setCreating(true)}><Plus /> New user</Button>}
      </PageHeader>
      <Card><CardContent>
        <Table>
          <TableHeader><TableRow>{["User", "Roles", "Rank", "PNRs", "Last login", "Status", ""].map((h) => <TableHead key={h}>{h}</TableHead>)}</TableRow></TableHeader>
          <TableBody>
            {users.data?.map((u) => (
              <TableRow key={u.id}>
                <TableCell><div className="font-medium">{u.username} {u.bot && <Badge variant="muted">bot</Badge>}</div><div className="text-xs text-muted-foreground">{u.name} · {u.id}</div></TableCell>
                <TableCell>
                  <div className="flex flex-wrap items-center gap-1">
                    {u.roles.map((r) => (
                      <Badge key={r} variant="secondary" className="gap-1">{r}{can("role:assign") && <button aria-label={`Revoke ${r}`} onClick={() => run(adminApi(`/api/admin/users/${u.id}/roles`, { body: { role: r, grant: false } }), `${r} revoked`)}><X className="size-3" /></button>}</Badge>
                    ))}
                    {can("role:assign") && roles.data && (
                      <Select value="" onValueChange={(r) => run(adminApi(`/api/admin/users/${u.id}/roles`, { body: { role: r, grant: true } }), `${r} granted`)}>
                        <SelectTrigger size="sm" className="h-6 w-24 text-xs"><SelectValue placeholder="+ role" /></SelectTrigger>
                        <SelectContent>{roles.data.roles.filter((r) => !u.roles.includes(r.code)).map((r) => <SelectItem key={r.code} value={r.code}>{r.code}</SelectItem>)}</SelectContent>
                      </Select>
                    )}
                  </div>
                </TableCell>
                <TableCell className="tabular">{u.rank}</TableCell>
                <TableCell className="tabular">{can("reservation:view_any") ? <Link className="text-primary" to={`/admin/bookings?q=${u.username}`}>{u.pnrs}</Link> : u.pnrs}</TableCell>
                <TableCell className="text-muted-foreground">{u.lastLogin.startsWith("0001") ? "never" : fmtDateTime(u.lastLogin)}</TableCell>
                <TableCell>{u.suspended ? <Badge variant="destructive">suspended</Badge> : <Badge variant="success">active</Badge>}</TableCell>
                <TableCell>{can("user:suspend") && u.id !== me?.id && (
                  <Button size="sm" variant={u.suspended ? "outline" : "ghost"} className={u.suspended ? "" : "text-destructive"} onClick={() => run(adminApi(`/api/admin/users/${u.id}/suspend`, { body: { suspended: !u.suspended } }), u.suspended ? "Reactivated" : "Suspended, sessions revoked")}>{u.suspended ? "Reactivate" : "Suspend"}</Button>
                )}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </CardContent></Card>
      <CreateUser open={creating} onOpenChange={setCreating} roles={roles.data?.roles.map((r) => r.code) ?? ["CUSTOMER"]} />
    </div>
  );
}

function CreateUser({ open, onOpenChange, roles }: { open: boolean; onOpenChange: (v: boolean) => void; roles: string[] }) {
  const qc = useQueryClient();
  const [f, setF] = useState({ username: "", name: "", email: "", password: "", role: "CUSTOMER" });
  const submit = async () => {
    try {
      await adminApi("/api/admin/users", { body: { ...f, roles: [f.role] } });
      toast.success("User created");
      qc.invalidateQueries({ queryKey: ["admin", "users"] });
      onOpenChange(false);
    } catch (e) { toast.error((e as Error).message); }
  };
  const field = (k: keyof typeof f, l: string, type = "text") => <div className="space-y-1.5"><Label>{l}</Label><Input type={type} value={f[k]} onChange={(e) => setF({ ...f, [k]: e.target.value })} /></div>;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader><DialogTitle>New user</DialogTitle></DialogHeader>
        <div className="grid gap-3 sm:grid-cols-2">
          {field("username", "Username")}{field("name", "Full name")}{field("email", "Email", "email")}{field("password", "Password", "password")}
          <div className="space-y-1.5"><Label>Role</Label><Select value={f.role} onValueChange={(v) => setF({ ...f, role: v })}><SelectTrigger><SelectValue /></SelectTrigger><SelectContent>{roles.map((r) => <SelectItem key={r} value={r}>{r}</SelectItem>)}</SelectContent></Select></div>
        </div>
        <DialogFooter><Button variant="outline" onClick={() => onOpenChange(false)}>Cancel</Button><Button onClick={submit}>Create</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
