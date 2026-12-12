"use client";

import * as React from "react";

import { useQueryState } from "@/hooks/use-query-state";

function useDebouncedValue<T>(value: T, delay = 300): T {
  const [debounced, setDebounced] = React.useState(value);
  React.useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), delay);
    return () => window.clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

export function useDebouncedQueryParam(key: string) {
  const [param, setParam] = useQueryState(key, "");
  const [input, setInput] = React.useState(param);
  const debounced = useDebouncedValue(input);

  React.useEffect(() => {
    if (debounced !== param) setParam(debounced);
  }, [debounced, param, setParam]);
  React.useEffect(() => {
    setInput((current) => (current === param ? current : param));
  }, [param]);

  return [input, setInput, param] as const;
}
