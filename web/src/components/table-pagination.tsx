"use client";

import { useEffect, useRef } from "react";

import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Pagination, PaginationContent, PaginationEllipsis, PaginationItem } from "@/components/ui/pagination";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { t } from "@/i18n";

interface TablePaginationProps {
  page: number; // 1-based
  pageSize: number;
  total?: number; // total (after filtering); omit when the upstream only reports has-more
  hasNextPage?: boolean;
  onPageChange: (p: number) => void;
  onPageSizeChange: (s: number) => void;
  pageSizeOptions?: number[];
}

export const DEFAULT_TABLE_PAGE_SIZE = 20;
export const TABLE_PAGE_SIZE_OPTIONS = [10, 20, 50, 100];

// pageWindows returns the sequence of page numbers / ellipsis to render.
function pageWindows(page: number, total: number): (number | "...")[] {
  if (total <= 7) return Array.from({ length: total }, (_, i) => i + 1);
  const out: (number | "...")[] = [1];
  if (page > 3) out.push("...");
  const lo = Math.max(2, page - 1);
  const hi = Math.min(total - 1, page + 1);
  for (let i = lo; i <= hi; i++) out.push(i);
  if (page < total - 2) out.push("...");
  out.push(total);
  return out;
}

export function TablePagination({
  page,
  pageSize,
  total,
  hasNextPage,
  onPageChange,
  onPageSizeChange,
  pageSizeOptions = TABLE_PAGE_SIZE_OPTIONS,
}: TablePaginationProps) {
  const totalKnown = typeof total === "number";
  const numericTotal = totalKnown ? total : 0;
  const totalPages = totalKnown ? Math.max(1, Math.ceil(numericTotal / pageSize)) : undefined;
  const safePage = totalKnown ? Math.min(Math.max(1, page), totalPages ?? 1) : Math.max(1, page);
  const from = numericTotal === 0 ? 0 : (safePage - 1) * pageSize + 1;
  const to = Math.min(safePage * pageSize, numericTotal);
  const canGoNext = totalKnown ? safePage < (totalPages ?? 1) : Boolean(hasNextPage);
  const shouldRenderPager = totalKnown ? (totalPages ?? 1) > 1 : safePage > 1 || Boolean(hasNextPage);
  const pages = totalKnown ? pageWindows(safePage, totalPages ?? 1) : [safePage];
  const onPageChangeRef = useRef(onPageChange);
  onPageChangeRef.current = onPageChange;

  useEffect(() => {
    if (totalKnown && page !== safePage) onPageChangeRef.current(safePage);
  }, [page, safePage, totalKnown]);

  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-t px-4 py-2 lg:px-6">
      <div className="text-muted-foreground flex items-center gap-2 text-xs">
        <Select value={String(pageSize)} onValueChange={(v) => onPageSizeChange(Number(v))}>
          <SelectTrigger size="sm" className="h-7 w-16 text-foreground">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {pageSizeOptions.map((s) => (
              <SelectItem key={s} value={String(s)}>
                {s}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <span>{t("per page")}</span>
        {totalKnown && numericTotal > 0 ? (
          <span className="tabular-nums">{t("{from}–{to} / {total} total", { from, to, total: numericTotal })}</span>
        ) : totalKnown ? (
          <span>{t("{total} total", { total: 0 })}</span>
        ) : (
          <span>{t("Page {page}", { page: safePage })}</span>
        )}
      </div>

      {shouldRenderPager && (
        <Pagination className="mx-0 w-auto justify-end">
          <PaginationContent>
            <PaginationItem>
              <Button
                variant="ghost"
                size="icon-sm"
                disabled={safePage === 1}
                onClick={() => onPageChange(safePage - 1)}
                aria-label={t("Previous page")}
              >
                <ChevronLeftIcon className="size-4" />
              </Button>
            </PaginationItem>
            {pages.map((p, i) =>
              p === "..." ? (
                <PaginationItem key={`el-${i}`}>
                  <PaginationEllipsis />
                </PaginationItem>
              ) : (
                <PaginationItem key={p}>
                  <Button
                    variant={p === safePage ? "outline" : "ghost"}
                    size="icon-sm"
                    onClick={() => onPageChange(p)}
                    aria-current={p === safePage ? "page" : undefined}
                  >
                    {p}
                  </Button>
                </PaginationItem>
              ),
            )}
            <PaginationItem>
              <Button
                variant="ghost"
                size="icon-sm"
                disabled={!canGoNext}
                onClick={() => onPageChange(safePage + 1)}
                aria-label={t("Next page")}
              >
                <ChevronRightIcon className="size-4" />
              </Button>
            </PaginationItem>
          </PaginationContent>
        </Pagination>
      )}
    </div>
  );
}
