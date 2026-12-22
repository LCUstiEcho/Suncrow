"use client";

import * as React from "react";

import { DEFAULT_TABLE_PAGE_SIZE, TABLE_PAGE_SIZE_OPTIONS } from "@/components/table-pagination";

export function useClientPagination<T>(
  items: readonly T[],
  resetKey: string,
  initialPageSize = DEFAULT_TABLE_PAGE_SIZE,
) {
  const [page, setPage] = React.useState(1);
  const [pageSize, setPageSizeState] = React.useState(
    TABLE_PAGE_SIZE_OPTIONS.includes(initialPageSize) ? initialPageSize : DEFAULT_TABLE_PAGE_SIZE,
  );
  const total = items.length;
  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const safePage = Math.min(Math.max(1, page), totalPages);

  // biome-ignore lint/correctness/useExhaustiveDependencies: resetKey is an intentional reset trigger.
  React.useEffect(() => {
    setPage(1);
  }, [resetKey]);

  React.useEffect(() => {
    if (page !== safePage) setPage(safePage);
  }, [page, safePage]);

  const pageItems = React.useMemo(
    () => items.slice((safePage - 1) * pageSize, safePage * pageSize),
    [items, pageSize, safePage],
  );

  return {
    page: safePage,
    pageSize,
    total,
    totalPages,
    pageItems,
    setPage,
    onPageSizeChange: (nextPageSize: number) => {
      setPageSizeState(nextPageSize);
      setPage(1);
    },
  };
}
