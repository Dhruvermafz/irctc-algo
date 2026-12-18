import { useEffect, useState } from "react";
import { NavLink, Navigate, Route, Routes, useNavigate } from "react-router-dom";
import {
  Activity, BadgeIndianRupee, BookOpen, Gauge, LayoutDashboard, LogOut, Moon, ScrollText, Settings2, ShieldAlert, ShieldCheck, Store, Sun, TrainFront, TrainTrack, Users, Waves,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Logo } from "@/components/logo";
import { AdminSession } from "@/lib/session";
import { cn } from "@/lib/utils";
import Dashboard from "./Dashboard";
import Flood from "./Flood";
import Health from "./Health";
import { RunDetail, RunsList } from "./Runs";
import Trains from "./Trains";
import Settings from "./Settings";
import Bookings from "./Bookings";
import Counter from "./Counter";
import Payments from "./Payments";
import UsersPage from "./Users";
import Roles from "./Roles";
import Fraud from "./Fraud";
import Ledger from "./Ledger";

export const NAV = [
  { group: "Monitor", items: [
    { to: "dashboard", label: "Dashboard", perm: "inventory:view", icon: LayoutDashboard },
    { to: "flood", label: "Flood Lab", perm: "flood:run", icon: Waves },
    { to: "health", label: "System health", perm: "system:health", icon: Activity },
  ] },
  { group: "Operations", items: [
    { to: "runs", label: "Train runs & seat maps", perm: "inventory:view", icon: TrainTrack },
    { to: "trains", label: "Train catalogue", perm: "train:view", icon: TrainFront },
    { to: "settings", label: "Quotas & settings", perm: "quota:view", icon: Settings2 },
  ] },
  { group: "Reservations", items: [
    { to: "bookings", label: "Bookings / PNR", perm: "reservation:view_any", icon: BookOpen },
    { to: "counter", label: "Counter booking", perm: "reservation:confirm", icon: Store },
    { to: "payments", label: "Payments, refunds & TDR", perm: "payment:view", icon: BadgeIndianRupee },
  ] },
  { group: "Access", items: [
    { to: "users", label: "Users", perm: "user:view", icon: Users },
    { to: "roles", label: "Roles & permissions", perm: "role:view", icon: ShieldCheck },
    { to: "fraud", label: "Fraud watch", perm: "user:view", icon: ShieldAlert },
  ] },
  { group: "Audit", items: [{ to: "ledger", label: "Ledger & audit trail", perm: "audit:view", icon: ScrollText }] },
];

function useDarkMode() {
  const [dark, setDark] = useState(() => localStorage.getItem("rs_admin_theme") !== "light");
  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
    localStorage.setItem("rs_admin_theme", dark ? "dark" : "light");
    return () => document.documentElement.classList.remove("dark");
  }, [dark]);
  return [dark, setDark] as const;
}

function Login() {
  const { login, logout, user, rank } = AdminSession.use();
  const [u, setU] = useState("");
  const [p, setP] = useState("");
  const [err, setErr] = useState<string | null>(null);
  return (
    <div className="grid min-h-screen place-items-center bg-background p-4">
      <Card className="w-full max-w-sm">
        <CardHeader><Logo sub="Ops console · mock" /><CardTitle className="mt-4">Sign in</CardTitle><CardDescription>Staff, admin or super-admin accounts only.</CardDescription></CardHeader>
        <CardContent>
          <form className="space-y-4" onSubmit={async (e) => {
            e.preventDefault(); setErr(null);
            try { await login(u, p); } catch (x) { setErr((x as Error).message); }
          }}>
            <div className="space-y-1.5"><Label htmlFor="au">Username</Label><Input id="au" value={u} onChange={(e) => setU(e.target.value)} autoComplete="username" required /></div>
            <div className="space-y-1.5"><Label htmlFor="ap">Password</Label><Input id="ap" type="password" value={p} onChange={(e) => setP(e.target.value)} autoComplete="current-password" required /></div>
            {err && <Alert variant="destructive"><AlertDescription>{err}</AlertDescription></Alert>}
            {user && rank < 20 && <Alert variant="destructive"><AlertDescription>@{user.username} has no console role. <button type="button" className="underline" onClick={logout}>Sign out</button></AlertDescription></Alert>}
            <Button className="w-full">Sign in</Button>
            <p className="text-xs text-muted-foreground">superadmin / super123 · admin / admin123 · staff / staff123</p>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}

function Shell() {
  const { user, can, rank, perms, logout } = AdminSession.use();
  const [dark, setDark] = useDarkMode();
  const nav = useNavigate();
  const groups = NAV.map((g) => ({ ...g, items: g.items.filter((i) => can(i.perm)) })).filter((g) => g.items.length);
  const first = groups[0]?.items[0]?.to;
  return (
    <div className="grid min-h-screen lg:grid-cols-[248px_1fr]">
      <aside className="flex flex-col gap-4 border-r bg-card px-3 py-4 lg:sticky lg:top-0 lg:h-screen">
        <div className="flex items-center justify-between px-2"><Logo sub="Ops console · mock" /></div>
        <nav className="flex-1 space-y-4 overflow-y-auto">
          {groups.map((g) => (
            <div key={g.group}>
              <div className="px-2 pb-1 text-[10px] font-medium uppercase tracking-widest text-muted-foreground">{g.group}</div>
              {g.items.map(({ to, label, icon: I }) => (
                <NavLink key={to} to={`/admin/${to}`} className={({ isActive }) => cn("flex items-center gap-2.5 rounded-md px-2 py-1.5 text-sm text-muted-foreground transition hover:bg-accent hover:text-foreground", isActive && "bg-accent font-medium text-foreground")}>
                  <I className="size-4" /> {label}
                </NavLink>
              ))}
            </div>
          ))}
        </nav>
        <div className="space-y-2 border-t px-2 pt-3 text-xs text-muted-foreground">
          <div className="text-sm font-medium text-foreground">{user?.name}</div>
          <div>{user?.roles.join(", ")} · rank {rank} · {perms.size} permissions</div>
          <div className="flex gap-1">
            <Button variant="outline" size="sm" onClick={() => setDark(!dark)} aria-label="Toggle theme">{dark ? <Sun /> : <Moon />}</Button>
            <Button variant="outline" size="sm" asChild><a href="/" target="_blank" rel="noreferrer"><Gauge /> Site</a></Button>
            <Button variant="outline" size="sm" onClick={() => { logout(); nav("/admin"); }}><LogOut /> Sign out</Button>
          </div>
        </div>
      </aside>
      <main className="min-w-0 px-4 py-6 lg:px-8">
        {!first ? <Alert><AlertDescription>Your roles grant no console permissions.</AlertDescription></Alert> : (
          <Routes>
            <Route index element={<Navigate to={first} replace />} />
            {can("inventory:view") && <Route path="dashboard" element={<Dashboard />} />}
            {can("flood:run") && <Route path="flood" element={<Flood />} />}
            {can("system:health") && <Route path="health" element={<Health />} />}
            {can("inventory:view") && <Route path="runs" element={<RunsList />} />}
            {can("inventory:view") && <Route path="runs/:no/:date" element={<RunDetail />} />}
            {can("train:view") && <Route path="trains" element={<Trains />} />}
            {can("quota:view") && <Route path="settings" element={<Settings />} />}
            {can("reservation:view_any") && <Route path="bookings" element={<Bookings />} />}
            {can("reservation:confirm") && <Route path="counter" element={<Counter />} />}
            {can("payment:view") && <Route path="payments" element={<Payments />} />}
            {can("user:view") && <Route path="users" element={<UsersPage />} />}
            {can("role:view") && <Route path="roles" element={<Roles />} />}
            {can("user:view") && <Route path="fraud" element={<Fraud />} />}
            {can("audit:view") && <Route path="ledger" element={<Ledger />} />}
            <Route path="*" element={<Navigate to={`/admin/${first}`} replace />} />
          </Routes>
        )}
      </main>
    </div>
  );
}

function Gate() {
  const { user, ready, rank } = AdminSession.use();
  useDarkMode();
  if (!ready) return null;
  if (!user || rank < 20) return <Login />;
  return <Shell />;
}

export default function AdminApp() {
  return <AdminSession.Provider><Gate /></AdminSession.Provider>;
}
