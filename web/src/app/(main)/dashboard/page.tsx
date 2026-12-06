"use client";

import * as React from "react";

import { useRouter } from "next/navigation";

export default function LegacyDashboardPage() {
  const router = useRouter();

  React.useEffect(() => {
    router.replace("/overview");
  }, [router]);

  return null;
}
