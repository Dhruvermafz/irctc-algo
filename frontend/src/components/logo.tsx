import { TrainFront } from "lucide-react";
import { cn } from "@/lib/utils";

export function Logo({ className, sub = "mock reservations" }: { className?: string; sub?: string }) {
  return (
    <span className={cn("flex items-center gap-2.5", className)}>
      <span className="grid size-9 place-items-center rounded-lg bg-primary text-primary-foreground shadow-sm">
        <TrainFront className="size-5 text-brand" strokeWidth={2.4} />
      </span>
      <span className="leading-tight">
        <span className="block text-[17px] font-semibold tracking-tight">RailSutra</span>
        <span className="block text-[11px] text-muted-foreground">{sub}</span>
      </span>
    </span>
  );
}
