// Small shared pieces for the console: page header, stat tiles, charts.
import { useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { adminApi } from "@/lib/api";
import { num } from "@/lib/format";
import { cn } from "@/lib/utils";

export function useAdmin<T>(key: unknown[], path: string, refetchInterval?: number, enabled = true) {
  return useQuery({ queryKey: ["admin", ...key], queryFn: () => adminApi<T>(path), refetchInterval, enabled });
}

export function PageHeader({ title, desc, children }: { title: string; desc?: string; children?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-end justify-between gap-3">
      <div><h1 className="text-xl font-semibold tracking-tight">{title}</h1>{desc && <p className="text-sm text-muted-foreground">{desc}</p>}</div>
      {children && <div className="flex flex-wrap items-center gap-2">{children}</div>}
    </div>
  );
}

export function Stat({ k, v, sub, className }: { k: string; v: ReactNode; sub?: ReactNode; className?: string }) {
  return (
    <div className={cn("rounded-xl border bg-card p-4", className)}>
      <div className="text-xs text-muted-foreground">{k}</div>
      <div className="mt-1 text-2xl font-semibold tracking-tight tabular">{v}</div>
      {sub && <div className="text-xs text-muted-foreground">{sub}</div>}
    </div>
  );
}
export const Stats = ({ children }: { children: ReactNode }) => <div className="mb-6 grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-6">{children}</div>;

// Single-series line chart: 2px line, recessive grid, one axis, crosshair tooltip.
export function LineChart({ points, unit, height = 180 }: { points: { y: number; label: string }[]; unit: string; height?: number }) {
  const ref = useRef<HTMLDivElement>(null);
  const [hover, setHover] = useState<number | null>(null);
  const W = 640, H = height, L = 44, R = 12, T = 10, B = 22;
  const max = Math.max(1, ...points.map((p) => p.y));
  const mag = Math.pow(10, Math.floor(Math.log10(max)));
  const top = Math.ceil(max / mag) * mag;
  const x = (i: number) => L + (i / Math.max(1, points.length - 1)) * (W - L - R);
  const y = (v: number) => T + (1 - v / top) * (H - T - B);
  const d = points.map((p, i) => `${i ? "L" : "M"}${x(i).toFixed(1)},${y(p.y).toFixed(1)}`).join("");
  const hp = hover !== null ? points[hover] : null;
  return (
    <div ref={ref} className="relative">
      <svg viewBox={`0 0 ${W} ${H}`} className="block w-full" role="img" aria-label={`${unit} over time`}
        onMouseMove={(e) => {
          const r = e.currentTarget.getBoundingClientRect();
          const px = ((e.clientX - r.left) / r.width) * W;
          const i = Math.round(((px - L) / (W - L - R)) * (points.length - 1));
          setHover(i >= 0 && i < points.length ? i : null);
        }}
        onMouseLeave={() => setHover(null)}>
        {[0, top / 2, top].map((t) => (
          <g key={t}>
            <line x1={L} x2={W - R} y1={y(t)} y2={y(t)} className="stroke-border" />
            <text x={L - 6} y={y(t) + 4} textAnchor="end" className="fill-muted-foreground text-[11px]">{num(Math.round(t))}</text>
          </g>
        ))}
        {points.length > 0 && (
          <>
            <text x={L} y={H - 4} className="fill-muted-foreground text-[11px]">{points[0].label}</text>
            <text x={W - R} y={H - 4} textAnchor="end" className="fill-muted-foreground text-[11px]">{points[points.length - 1].label}</text>
          </>
        )}
        <path d={d} fill="none" stroke="#338ced" strokeWidth={2} strokeLinejoin="round" />
        {hp && hover !== null && (
          <>
            <line x1={x(hover)} x2={x(hover)} y1={T} y2={H - B} className="stroke-muted-foreground" strokeDasharray="3 3" />
            <circle cx={x(hover)} cy={y(hp.y)} r={4} fill="#338ced" className="stroke-card" strokeWidth={2} />
          </>
        )}
      </svg>
      {hp && hover !== null && (
        <div className="pointer-events-none absolute -translate-x-1/2 -translate-y-full rounded-md border bg-popover px-2 py-1 text-xs shadow" style={{ left: `${(x(hover) / W) * 100}%`, top: `${(y(hp.y) / H) * 100}%` }}>
          <b className="tabular">{num(hp.y)}</b> {unit} · {hp.label}
        </div>
      )}
    </div>
  );
}

// Horizontal magnitude bars, one hue, every bar labelled with its value.
export function Bars({ data }: { data: Record<string, number> }) {
  const rows = Object.entries(data).sort((a, b) => b[1] - a[1]);
  const max = Math.max(1, ...rows.map((r) => r[1]));
  if (!rows.length) return <p className="text-sm text-muted-foreground">No data yet.</p>;
  return (
    <div className="space-y-2">
      {rows.map(([k, v]) => (
        <div key={k} className="grid grid-cols-[110px_1fr_64px] items-center gap-3 text-sm" title={`${k}: ${num(v)}`}>
          <span className="truncate">{k}</span>
          <div className="h-3 overflow-hidden rounded bg-muted"><div className="h-full rounded-r bg-[#338ced]" style={{ width: `${(v / max) * 100}%` }} /></div>
          <span className="text-right font-medium tabular">{num(v)}</span>
        </div>
      ))}
    </div>
  );
}
