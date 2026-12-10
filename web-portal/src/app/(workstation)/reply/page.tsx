import { AccessDenied } from "../../../components/AccessDenied";
import { requireRole } from "../../../lib/session";
import ReplyPageClient from "./page-client";

const ALLOWED_ROLES = ["ADVOCATE", "ADMIN"] as const;

export default async function ReplyPage() {
  const gate = await requireRole(ALLOWED_ROLES);
  if (!gate.ok) return <AccessDenied role={gate.session.role} />;
  return <ReplyPageClient />;
}
