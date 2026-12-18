import { useState } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { SiteSession } from "@/lib/session";

function useAfter() {
  const loc = useLocation();
  return (loc.state as { from?: string } | null)?.from ?? "/";
}

export function LoginPage() {
  const { login } = SiteSession.use();
  const nav = useNavigate();
  const after = useAfter();
  const [u, setU] = useState("");
  const [p, setP] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  return (
    <Card className="mx-auto mt-6 max-w-sm">
      <CardHeader><CardTitle>Log in</CardTitle><CardDescription>Mock accounts: <b>demo / demo123</b> or cust01…cust40 / pass123</CardDescription></CardHeader>
      <CardContent>
        <form className="space-y-4" onSubmit={async (e) => {
          e.preventDefault(); setBusy(true); setErr(null);
          try { await login(u, p); nav(after, { replace: true }); } catch (x) { setErr((x as Error).message); } finally { setBusy(false); }
        }}>
          <div className="space-y-1.5"><Label htmlFor="u">Username</Label><Input id="u" autoComplete="username" value={u} onChange={(e) => setU(e.target.value)} required /></div>
          <div className="space-y-1.5"><Label htmlFor="p">Password</Label><Input id="p" type="password" autoComplete="current-password" value={p} onChange={(e) => setP(e.target.value)} required /></div>
          {err && <Alert variant="destructive"><AlertDescription>{err}</AlertDescription></Alert>}
          <Button className="w-full" disabled={busy}>{busy ? "Signing in…" : "Log in"}</Button>
          <p className="text-center text-sm text-muted-foreground">New here? <Link to="/register" state={{ from: after }} className="text-primary">Create an account</Link></p>
        </form>
      </CardContent>
    </Card>
  );
}

export function RegisterPage() {
  const { register } = SiteSession.use();
  const nav = useNavigate();
  const after = useAfter();
  const [f, setF] = useState({ name: "", username: "", email: "", mobile: "", password: "" });
  const [err, setErr] = useState<string | null>(null);
  const field = (k: keyof typeof f, label: string, props: React.ComponentProps<"input"> = {}) => (
    <div className="space-y-1.5"><Label htmlFor={k}>{label}</Label><Input id={k} value={f[k]} onChange={(e) => setF({ ...f, [k]: e.target.value })} {...props} /></div>
  );
  return (
    <Card className="mx-auto mt-6 max-w-md">
      <CardHeader><CardTitle>Create a mock account</CardTitle><CardDescription>Don't reuse a real password. This is a demo.</CardDescription></CardHeader>
      <CardContent>
        <form className="space-y-4" onSubmit={async (e) => {
          e.preventDefault(); setErr(null);
          try { await register(f); nav(after, { replace: true }); } catch (x) { setErr((x as Error).message); }
        }}>
          {field("name", "Full name", { required: true })}
          <div className="grid gap-4 sm:grid-cols-2">{field("username", "Username", { required: true, minLength: 3 })}{field("mobile", "Mobile", { pattern: "[0-9]{10}", inputMode: "numeric" })}</div>
          {field("email", "Email (not verified)", { type: "email" })}
          {field("password", "Password", { type: "password", required: true, minLength: 4 })}
          {err && <Alert variant="destructive"><AlertDescription>{err}</AlertDescription></Alert>}
          <Button className="w-full">Register</Button>
        </form>
      </CardContent>
    </Card>
  );
}
