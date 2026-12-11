import type { ComponentType, SVGProps } from "react";
import {
  AlertTriangle,
  CalendarX2,
  CheckCircle2,
  CircleHelp,
  CircleSlash,
  Clock3,
  CloudOff,
  Lock,
  SearchX,
  ShieldCheck,
  ShieldX,
} from "lucide-react";

/*
 * The only way a status is shown in this portal. Every state renders an icon, a text label and a
 * colour together, so no state depends on colour (deuteranopia and protanopia safe).
 */
export type StatusState =
  | "valid"
  | "invalid"
  | "sanctioned"
  | "expired"
  | "notFound"
  | "unknown"
  | "notChecked"
  | "privileged"
  | "offline"
  | "online"
  | "pending";

type Icon = ComponentType<SVGProps<SVGSVGElement>>;

const STYLES: Record<StatusState, { icon: Icon; className: string }> = {
  valid: { icon: ShieldCheck, className: "border-emerald bg-emerald-tint text-emerald" },
  online: { icon: CheckCircle2, className: "border-emerald bg-emerald-tint text-emerald" },
  invalid: { icon: ShieldX, className: "border-crimson bg-crimson-tint text-crimson" },
  sanctioned: { icon: AlertTriangle, className: "border-crimson bg-crimson-tint text-crimson" },
  expired: { icon: CalendarX2, className: "border-crimson bg-crimson-tint text-crimson" },
  notFound: { icon: SearchX, className: "border-strong bg-surface text-ink" },
  unknown: { icon: CircleHelp, className: "border-strong bg-surface text-ink" },
  notChecked: { icon: CircleSlash, className: "border-strong bg-surface text-ink" },
  pending: { icon: Clock3, className: "border-strong bg-surface text-ink" },
  privileged: { icon: Lock, className: "border-amber bg-amber-tint text-amber" },
  offline: { icon: CloudOff, className: "border-offline bg-offline-tint text-offline" },
};

interface StatusBadgeProps {
  state: StatusState;
  /** Visible label. Callers pass server wording or an i18n string; it is always rendered. */
  label: string;
  size?: "md" | "lg";
  className?: string;
}

export function StatusBadge({ state, label, size = "md", className = "" }: StatusBadgeProps) {
  const { icon: StateIcon, className: tone } = STYLES[state];
  const sizing =
    size === "lg" ? "gap-3 rounded-xl border-2 px-4 py-3 text-xl font-bold" : "gap-2 rounded-full border px-3 py-1 text-sm font-semibold";
  return (
    <span data-status={state} className={`inline-flex items-center ${sizing} ${tone} ${className}`}>
      <StateIcon aria-hidden="true" className={size === "lg" ? "h-7 w-7 shrink-0" : "h-4 w-4 shrink-0"} />
      <span>{label}</span>
    </span>
  );
}
