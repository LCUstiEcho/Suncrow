"use client";

import * as React from "react";

import { useRouter } from "next/navigation";

import { Skeleton } from "@/components/ui/skeleton";

// Legacy entry point: the audit view now lives in the User management tabs.
// Keep this route working for bookmarks and external links.
export default function LoginAuditPage() {
  const router = useRouter();

  React.useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    params.set("tab", "audit");
    router.replace(`/system/users?${params.toString()}`);
  }, [router]);

  return (
    <div className="flex w-full flex-col gap-4 md:gap-5">
      <Skeleton className="h-8 w-48" />
      <div className="grid gap-3 sm:grid-cols-3">
        <Skeleton className="h-24" />
        <Skeleton className="h-24" />
        <Skeleton className="h-24" />
      </div>
      <Skeleton className="h-96" />
    </div>
  );
}
