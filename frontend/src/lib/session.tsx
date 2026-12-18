import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, tokens, type Meta, type Scope, type User } from "./api";

interface SessionCtx {
  user: User | null;
  perms: Set<string>;
  rank: number;
  ready: boolean;
  login: (u: string, p: string) => Promise<User>;
  register: (f: Record<string, string>) => Promise<User>;
  logout: () => void;
  can: (p: string) => boolean;
}

function makeSession(scope: Scope) {
  const Ctx = createContext<SessionCtx | null>(null);
  function Provider({ children }: { children: ReactNode }) {
    const [user, setUser] = useState<User | null>(null);
    const [perms, setPerms] = useState<Set<string>>(new Set());
    const [rank, setRank] = useState(0);
    const [ready, setReady] = useState(false);
    const apply = (j: { user: User; permissions: string[]; rank?: number }) => {
      setUser(j.user);
      setPerms(new Set(j.permissions));
      setRank(j.rank ?? 0);
      return j.user;
    };
    const clear = useCallback(() => { tokens.set(scope, null); setUser(null); setPerms(new Set()); setRank(0); }, []);
    useEffect(() => {
      if (!tokens.get(scope)) { setReady(true); return; }
      api<{ user: User; permissions: string[]; rank: number }>("/api/me", { scope }).then(apply).catch(clear).finally(() => setReady(true));
      const onUnauth = (e: Event) => (e as CustomEvent).detail === scope && clear();
      window.addEventListener("rs:unauthorized", onUnauth);
      return () => window.removeEventListener("rs:unauthorized", onUnauth);
    }, [clear]);
    const login = async (username: string, password: string) => {
      const j = await api<{ token: string; user: User; permissions: string[]; rank: number }>("/api/auth/login", { body: { username, password }, scope });
      tokens.set(scope, j.token);
      return apply(j);
    };
    const register = async (f: Record<string, string>) => {
      const j = await api<{ token: string; user: User; permissions: string[] }>("/api/auth/register", { body: f, scope });
      tokens.set(scope, j.token);
      return apply(j);
    };
    const logout = () => { api("/api/auth/logout", { method: "POST", scope }).catch(() => {}); clear(); };
    return <Ctx.Provider value={{ user, perms, rank, ready, login, register, logout, can: (p) => perms.has(p) }}>{children}</Ctx.Provider>;
  }
  function use() {
    const c = useContext(Ctx);
    if (!c) throw new Error("session provider missing");
    return c;
  }
  return { Provider, use };
}

export const SiteSession = makeSession("site");
export const AdminSession = makeSession("admin");

export function useMeta() {
  return useQuery({ queryKey: ["meta"], queryFn: () => api<Meta>("/api/meta"), staleTime: 30_000 });
}
