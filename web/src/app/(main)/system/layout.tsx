"use client";

import { usePathname } from "next/navigation";

import { RequirePermission } from "@/components/require-permission";

// Most system pages are admin-only. Approval records are the exception: an
// operator holds approve_task and may open the records page without the rest of
// /system. This client guard backs up the hidden sidebar entries on direct URLs.
export default function SystemLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  const pathname = usePathname();
  const permission = pathname.startsWith("/system/intercept/approvals") ? "approve_task" : "system_admin";
  return <RequirePermission permission={permission}>{children}</RequirePermission>;
}
