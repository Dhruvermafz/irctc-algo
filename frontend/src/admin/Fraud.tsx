import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { adminApi } from "@/lib/api";
import { AdminSession } from "@/lib/session";
import { PageHeader, useAdmin } from "./kit";

interface Suspect { userId: string; username: string; last10m: number; lastMinute: number; totalPnrs: number; bot: boolean; suspended: boolean }

export default function Fraud() {
  const { can } = AdminSession.use();
  const qc = useQueryClient();
  const q = useAdmin<{ threshold: number; suspects: Suspect[] }>(["fraud"], "/api/admin/fraud", 3000);
  return (
    <div>
      <PageHeader title="Fraud watch" desc={`Accounts with ${q.data?.threshold ?? "…"}+ booking attempts in 10 minutes. Flood-lab bots are listed but exempt from rate limits.`} />
      <Card><CardContent>
        <Table>
          <TableHeader><TableRow>{["User", "Last 10 min", "Last minute", "Total PNRs", "Flags", ""].map((h) => <TableHead key={h}>{h}</TableHead>)}</TableRow></TableHeader>
          <TableBody>
            {q.data?.suspects.map((s) => (
              <TableRow key={s.userId}>
                <TableCell><b>{s.username}</b> <span className="text-xs text-muted-foreground">{s.userId}</span></TableCell>
                <TableCell className="tabular">{s.last10m}</TableCell><TableCell className="tabular">{s.lastMinute}</TableCell><TableCell className="tabular">{s.totalPnrs}</TableCell>
                <TableCell className="space-x-1">{s.bot ? <Badge variant="muted">bot</Badge> : <Badge variant="destructive">velocity</Badge>}{s.suspended && <Badge variant="secondary">suspended</Badge>}</TableCell>
                <TableCell>{can("user:suspend") && !s.bot && !s.suspended && <Button size="sm" variant="ghost" className="text-destructive" onClick={() => adminApi(`/api/admin/users/${s.userId}/suspend`, { body: { suspended: true } }).then(() => { toast.success("Suspended"); qc.invalidateQueries({ queryKey: ["admin", "fraud"] }); }, (e) => toast.error((e as Error).message))}>Suspend</Button>}</TableCell>
              </TableRow>
            ))}
            {q.data && !q.data.suspects.length && <TableRow><TableCell colSpan={6} className="py-8 text-center text-muted-foreground">No suspicious accounts right now.</TableCell></TableRow>}
          </TableBody>
        </Table>
      </CardContent></Card>
    </div>
  );
}
