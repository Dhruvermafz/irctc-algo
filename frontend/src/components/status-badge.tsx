import { Badge } from "@/components/ui/badge";
import { tone } from "@/lib/format";
import { cn } from "@/lib/utils";

export function StatusBadge({ s, className }: { s: string; className?: string }) {
  return <Badge variant={tone(s)} className={cn("font-mono tracking-tight", className)}>{s}</Badge>;
}
