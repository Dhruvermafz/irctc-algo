import { Link, NavLink, Navigate, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { CircleUser, LogOut, Megaphone, ShieldAlert, Ticket, Users } from "lucide-react";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Logo } from "@/components/logo";
import { SiteSession, useMeta } from "@/lib/session";
import { cn } from "@/lib/utils";
import Home from "./Home";
import TrainList from "./TrainList";
import Passengers from "./Passengers";
import Pay from "./Pay";
import TicketPage from "./TicketPage";
import Transactions from "./Transactions";
import { PnrPage, SchedulePage, VacancyPage } from "./Enquiries";
import Profile from "./Profile";
import { LoginPage, RegisterPage } from "./Auth";
import type { ReactNode } from "react";

const nav = [
  ["/", "Book"],
  ["/pnr", "PNR status"],
  ["/schedule", "Schedule & live"],
  ["/vacancy", "Chart vacancy"],
  ["/bookings", "My bookings"],
] as const;

function Header() {
  const { user, logout } = SiteSession.use();
  const nav2 = useNavigate();
  return (
    <header className="sticky top-0 z-40 border-b bg-background/85 backdrop-blur">
      <div className="mx-auto flex h-16 max-w-6xl items-center gap-6 px-4">
        <Link to="/" aria-label="RailSutra home"><Logo /></Link>
        <nav className="hidden flex-1 items-center gap-1 md:flex">
          {nav.map(([to, label]) => (
            <NavLink key={to} to={to} end={to === "/"} className={({ isActive }) => cn("rounded-md px-3 py-2 text-sm font-medium text-muted-foreground transition hover:text-foreground", isActive && "bg-secondary text-foreground")}>
              {label}
            </NavLink>
          ))}
        </nav>
        <div className="ml-auto flex items-center gap-2">
          {user ? (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline" size="sm"><CircleUser /> {user.name?.split(" ")[0] || user.username}</Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-56">
                <DropdownMenuLabel className="font-normal">
                  <div className="font-medium">{user.name || user.username}</div>
                  <div className="text-xs text-muted-foreground">@{user.username}</div>
                </DropdownMenuLabel>
                <DropdownMenuSeparator />
                <DropdownMenuItem onSelect={() => nav2("/bookings")}><Ticket /> My bookings</DropdownMenuItem>
                <DropdownMenuItem onSelect={() => nav2("/profile")}><Users /> Master passenger list</DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem onSelect={() => { logout(); nav2("/"); }}><LogOut /> Log out</DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          ) : (
            <>
              <Button variant="ghost" size="sm" asChild><Link to="/login">Log in</Link></Button>
              <Button size="sm" asChild><Link to="/register">Register</Link></Button>
            </>
          )}
        </div>
      </div>
      <nav className="flex gap-1 overflow-x-auto px-3 pb-2 md:hidden">
        {nav.map(([to, label]) => (
          <NavLink key={to} to={to} end={to === "/"} className={({ isActive }) => cn("shrink-0 rounded-full border px-3 py-1 text-xs", isActive && "bg-primary text-primary-foreground border-primary")}>{label}</NavLink>
        ))}
      </nav>
    </header>
  );
}

function Banners() {
  const { data: m } = useMeta();
  if (!m) return null;
  return (
    <>
      {m.maintenance && (
        <div className="bg-destructive/10 text-destructive"><div className="mx-auto flex max-w-6xl items-center gap-2 px-4 py-2 text-sm"><ShieldAlert className="size-4" /> Booking is paused for maintenance.</div></div>
      )}
      {m.announcement && (
        <div className="border-b bg-warning/10"><div className="mx-auto flex max-w-6xl items-center gap-2 px-4 py-2 text-sm"><Megaphone className="size-4 text-warning" /> {m.announcement}</div></div>
      )}
    </>
  );
}

/** Wraps routes that need a passenger login. */
export function RequireLogin({ children }: { children: ReactNode }) {
  const { user, ready } = SiteSession.use();
  const loc = useLocation();
  if (!ready) return null;
  if (!user) return <Navigate to="/login" state={{ from: loc.pathname + loc.search }} replace />;
  return <>{children}</>;
}

export default function SiteApp() {
  return (
    <SiteSession.Provider>
      <div className="flex min-h-screen flex-col">
        <div className="bg-foreground px-4 py-1.5 text-center text-[11px] tracking-wide text-background/80 no-print">
          MOCK DEMO · simulated trains, fares and payments · not affiliated with IRCTC or Indian Railways · no real tickets are issued
        </div>
        <div className="no-print"><Header /><Banners /></div>
        <main className="mx-auto w-full max-w-6xl flex-1 px-4 py-6 md:py-8">
          <Routes>
            <Route index element={<Home />} />
            <Route path="trains" element={<TrainList />} />
            <Route path="book" element={<RequireLogin><Passengers /></RequireLogin>} />
            <Route path="pay/:pnr" element={<RequireLogin><Pay /></RequireLogin>} />
            <Route path="ticket/:pnr" element={<RequireLogin><TicketPage /></RequireLogin>} />
            <Route path="bookings" element={<RequireLogin><Transactions /></RequireLogin>} />
            <Route path="profile" element={<RequireLogin><Profile /></RequireLogin>} />
            <Route path="pnr" element={<PnrPage />} />
            <Route path="schedule" element={<SchedulePage />} />
            <Route path="vacancy" element={<VacancyPage />} />
            <Route path="login" element={<LoginPage />} />
            <Route path="register" element={<RegisterPage />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </main>
        <footer className="border-t bg-card no-print">
          <div className="mx-auto flex max-w-6xl flex-col gap-2 px-4 py-6 text-xs text-muted-foreground md:flex-row md:justify-between">
            <span>RailSutra is a fictional brand for a software demo. Station names are real places; every train, fare, seat and payment is invented.</span>
            <Link to="/admin" className="underline-offset-4 hover:underline">Ops console →</Link>
          </div>
        </footer>
      </div>
    </SiteSession.Provider>
  );
}
