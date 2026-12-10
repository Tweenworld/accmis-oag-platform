import { AccessDenied } from "../../../components/AccessDenied";
import { requireRole } from "../../../lib/session";
import TriagePageClient from "./page-client";

const ALLOWED_ROLES = ["CLERK", "ADMIN"] as const;

export default async function TriagePage() {
  const gate = await requireRole(ALLOWED_ROLES);
  if (!gate.ok) return <AccessDenied role={gate.session.role} />;
  return <TriagePageClient />;
}
