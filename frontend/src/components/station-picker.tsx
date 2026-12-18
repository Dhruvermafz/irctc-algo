import { useState } from "react";
import { MapPin, ChevronsUpDown } from "lucide-react";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import type { Station } from "@/lib/api";
import { cn } from "@/lib/utils";

/** Searchable station combobox (shadcn Popover + Command). */
export function StationPicker({ stations, value, onChange, label, className }: { stations: Station[]; value: string; onChange: (c: string) => void; label: string; className?: string }) {
  const [open, setOpen] = useState(false);
  const sel = stations.find((s) => s.code === value);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button type="button" aria-label={label} className={cn("group flex w-full items-center gap-3 rounded-lg border bg-background px-3 py-2.5 text-left transition hover:border-ring/60 focus-visible:ring-[3px] focus-visible:ring-ring/40 outline-none", className)}>
          <MapPin className="size-4 shrink-0 text-muted-foreground" />
          <span className="min-w-0 flex-1">
            <span className="block text-[11px] font-medium uppercase tracking-wider text-muted-foreground">{label}</span>
            <span className="block truncate font-medium">{sel ? sel.name : "Select station"} {sel && <span className="text-muted-foreground font-normal">· {sel.code}</span>}</span>
          </span>
          <ChevronsUpDown className="size-4 text-muted-foreground opacity-60" />
        </button>
      </PopoverTrigger>
      <PopoverContent className="w-[--radix-popover-trigger-width] min-w-72 p-0" align="start">
        <Command filter={(v, q) => (v.toLowerCase().includes(q.toLowerCase()) ? 1 : 0)}>
          <CommandInput placeholder="Search city or station code…" />
          <CommandList>
            <CommandEmpty>No station found.</CommandEmpty>
            <CommandGroup>
              {stations.map((s) => (
                <CommandItem key={s.code} value={`${s.name} ${s.code} ${s.state}`} onSelect={() => { onChange(s.code); setOpen(false); }}>
                  <span className="w-12 font-mono text-xs text-muted-foreground">{s.code}</span>
                  <span className="flex-1">{s.name}</span>
                  <span className="text-xs text-muted-foreground">{s.state}</span>
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  );
}
