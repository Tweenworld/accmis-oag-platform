import { AccessDenied } from "../../../components/AccessDenied";
import { requireRole } from "../../../lib/session";
import CasesPageClient from "./page-client";

const ALLOWED_ROLES = ["COUNSEL", "PROSECUTOR", "MEDIATOR", "SUPERVISOR", "COMMISSIONER", "AUDITOR", "ADMIN"] as const;

export default async function CasesPage() {
  const gate = await requireRole(ALLOWED_ROLES);
  if (!gate.ok) return <AccessDenied role={gate.session.role} />;
  return <CasesPageClient role={gate.session.role} acr={gate.session.acr} subject={gate.session.sub} />;
}
