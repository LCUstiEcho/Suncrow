"use client";

import * as React from "react";

import Link from "next/link";

import {
  CalendarClockIcon,
  HistoryIcon,
  PauseIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  Trash2Icon,
  ZapIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import type { ScanProfile, ScanSchedule, ScanScheduleRun } from "@/lib/types";

import { ScanTime, scanTargets, scopeFromLines } from "../_components/scan-shared";

type ScheduleMode = "interval" | "daily" | "weekly" | "monthly" | "custom";

const INTERVAL_HOURS = ["1", "2", "3", "4", "6", "8", "12"];
const MINUTE_STEPS = ["0", "15", "30", "45"];
const WEEKDAYS = ["0", "1", "2", "3", "4", "5", "6"];
const WEEKDAY_KEYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
const MONTH_DAYS = Array.from({ length: 31 }, (_, i) => String(i + 1));

function timeParts(value: string): { hour: string; minute: string } {
  const [hour = "2", minute = "0"] = value.split(":");
  return { hour: String(Number(hour) || 0), minute: String(Number(minute) || 0) };
}

function timeValue(hour: string, minute: string): string {
  return `${String(Number(hour) || 0).padStart(2, "0")}:${String(Number(minute) || 0).padStart(2, "0")}`;
}

function inferSchedule(expr: string): {
  mode: ScheduleMode;
  intervalHours?: string;
  minute?: string;
  time?: string;
  weekday?: string;
  monthDay?: string;
} {
  const parts = expr.trim().split(/\s+/);
  if (parts.length !== 5) return { mode: "custom" };
  const [minute, hour, day, month, weekday] = parts;
  const isNumber = (value: string) => /^\d+$/.test(value);
  if (isNumber(minute) && hour === "*" && day === "*" && month === "*" && weekday === "*") {
    return { mode: "interval", intervalHours: "1", minute };
  }
  const interval = hour.match(/^\*\/(\d+)$/);
  if (isNumber(minute) && interval && day === "*" && month === "*" && weekday === "*") {
    return { mode: "interval", intervalHours: interval[1], minute };
  }
  if (isNumber(minute) && isNumber(hour) && day === "*" && month === "*" && weekday === "*") {
    return { mode: "daily", time: timeValue(hour, minute) };
  }
  if (isNumber(minute) && isNumber(hour) && day === "*" && month === "*" && isNumber(weekday)) {
    return { mode: "weekly", time: timeValue(hour, minute), weekday: weekday === "7" ? "0" : weekday };
  }
  if (isNumber(minute) && isNumber(hour) && isNumber(day) && month === "*" && weekday === "*") {
    return { mode: "monthly", time: timeValue(hour, minute), monthDay: day };
  }
  return { mode: "custom" };
}

export default function ScanSchedulesPage() {
  const [schedules, setSchedules] = React.useState<ScanSchedule[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [dialog, setDialog] = React.useState<{ open: boolean; edit?: ScanSchedule }>({ open: false });
  const [history, setHistory] = React.useState<ScanSchedule | null>(null);

  const load = React.useCallback(async () => {
    try {
      const r = await api.scanSchedules();
      setSchedules(r.schedules ?? []);
    } catch (err) {
      toast.error(t("Failed to load scan schedules: {error}", { error: (err as Error).message }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);
  React.useEffect(() => setVisibleInterval(load, 15000), [load]);

  const act = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn();
      toast.success(ok);
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    }
  };

  const remove = async (sc: ScanSchedule) => {
    try {
      await api.scanDeleteSchedule(sc.id);
      toast.success(t("Schedule deleted"));
      await load();
    } catch (err) {
      toast.error((err as Error).message);
    }
  };

  return (
    <div className="p-4 md:p-6">
      <div className="mb-5 flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 font-semibold text-xl">
            <CalendarClockIcon className="size-5 text-primary" /> {t("Scan schedules")}
          </h1>
          <p className="mt-1 max-w-3xl text-muted-foreground text-sm">
            {t(
              "Schedules create one-shot jobs from the same workflow at the cadence you choose. Missed and overlap policies are enforced per time slot; run-now does not move the next scheduled time.",
            )}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
            <RefreshCwIcon className={loading ? "size-4 animate-spin" : "size-4"} />
          </Button>
          <Button size="sm" onClick={() => setDialog({ open: true })}>
            <PlusIcon className="size-4" /> {t("New schedule")}
          </Button>
        </div>
      </div>

      {loading ? (
        <div className="grid gap-3 lg:grid-cols-2">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-44 rounded-xl" />
          ))}
        </div>
      ) : schedules.length === 0 ? (
        <Card>
          <CardContent className="flex flex-col items-center gap-3 py-14 text-center">
            <CalendarClockIcon className="size-10 text-muted-foreground/50" />
            <div>
              <p className="font-medium">{t("No scan schedules yet")}</p>
              <p className="mt-1 text-muted-foreground text-sm">
                {t("Create a schedule for recurring recon. The scheduler runs independently of agent triggers.")}
              </p>
            </div>
            <Button onClick={() => setDialog({ open: true })}>
              <PlusIcon className="size-4" /> {t("New schedule")}
            </Button>
          </CardContent>
        </Card>
      ) : (
        <div className="grid gap-3 lg:grid-cols-2">
          {schedules.map((sc) => (
            <ScheduleCard
              key={sc.id}
              schedule={sc}
              onEdit={() => setDialog({ open: true, edit: sc })}
              onHistory={() => setHistory(sc)}
              onRun={() => act(() => api.scanRunScheduleNow(sc.id), t("Run queued"))}
              onToggle={() =>
                act(
                  () => (sc.enabled ? api.scanPauseSchedule(sc.id) : api.scanResumeSchedule(sc.id)),
                  sc.enabled ? t("Schedule paused") : t("Schedule resumed"),
                )
              }
              onDelete={() => void remove(sc)}
            />
          ))}
        </div>
      )}

      <ScheduleDialog
        open={dialog.open}
        edit={dialog.edit}
        onOpenChange={(open) => setDialog((d) => ({ ...d, open }))}
        onSaved={load}
      />
      <HistoryDialog schedule={history} onOpenChange={(open) => !open && setHistory(null)} />
    </div>
  );
}

function ScheduleCard({
  schedule,
  onEdit,
  onHistory,
  onRun,
  onToggle,
  onDelete,
}: {
  schedule: ScanSchedule;
  onEdit: () => void;
  onHistory: () => void;
  onRun: () => void;
  onToggle: () => void;
  onDelete: () => void;
}) {
  const targets = scanTargets(schedule.scope as Record<string, unknown> | undefined);
  return (
    <Card>
      <CardHeader className="pb-2">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <CardTitle className="truncate text-base">{schedule.name}</CardTitle>
            <div className="mt-1 flex flex-wrap items-center gap-1.5">
              <Badge variant={schedule.enabled ? "default" : "secondary"} className="text-[10px]">
                {schedule.enabled ? t("Enabled") : t("Paused")}
              </Badge>
              <Badge variant="outline" className="font-mono text-[10px]">
                {schedule.cron_expr}
              </Badge>
              <Badge variant="outline" className="text-[10px]">
                {schedule.timezone}
              </Badge>
              <Badge variant="outline" className="text-[10px]">
                {schedule.node_placement}
              </Badge>
            </div>
          </div>
          <span className="font-mono text-muted-foreground text-xs">#{schedule.id}</span>
        </div>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="grid gap-2 text-xs sm:grid-cols-2">
          <div>
            <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Next run")}</p>
            <ScanTime value={schedule.next_run_at} className="text-xs text-foreground" />
          </div>
          <div>
            <p className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Last run")}</p>
            <ScanTime value={schedule.last_run_at} className="text-xs text-foreground" />
          </div>
        </div>
        <div className="flex flex-wrap gap-1">
          {targets.slice(0, 5).map((target) => (
            <Badge key={target} variant="secondary" className="max-w-full font-mono text-[10px]">
              <span className="truncate">{target}</span>
            </Badge>
          ))}
          {targets.length > 5 && (
            <Badge variant="outline" className="text-[10px]">
              +{targets.length - 5}
            </Badge>
          )}
        </div>
        <div className="flex flex-wrap gap-x-3 gap-y-1 border-t pt-2 text-[10px] text-muted-foreground">
          <span>
            {t("Missed")}: {schedule.missed_policy}
          </span>
          <span>
            {t("Overlap")}: {schedule.overlap_policy}
          </span>
          <span>
            {t("Grace")}: {schedule.grace_seconds}s
          </span>
        </div>
        <div className="flex flex-wrap items-center justify-end gap-1">
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={onRun}>
            <ZapIcon className="size-3.5" /> {t("Run now")}
          </Button>
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={onHistory}>
            <HistoryIcon className="size-3.5" /> {t("History")}
          </Button>
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={onEdit}>
            <PencilIcon className="size-3.5" /> {t("Edit")}
          </Button>
          <Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={onToggle}>
            {schedule.enabled ? <PauseIcon className="size-3.5" /> : <PlayIcon className="size-3.5" />}
            {schedule.enabled ? t("Pause") : t("Resume")}
          </Button>
          <Button variant="ghost" size="sm" className="h-7 px-2 text-destructive text-xs" onClick={onDelete}>
            <Trash2Icon className="size-3.5" /> {t("Delete")}
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}

function ScheduleDialog({
  open,
  edit,
  onOpenChange,
  onSaved,
}: {
  open: boolean;
  edit?: ScanSchedule;
  onOpenChange: (open: boolean) => void;
  onSaved: () => void | Promise<void>;
}) {
  const [templates, setTemplates] = React.useState<ScanProfile[]>([]);
  const [name, setName] = React.useState("");
  const [targets, setTargets] = React.useState("");
  const [profileId, setProfileId] = React.useState("");
  const [mode, setMode] = React.useState<ScheduleMode>("daily");
  const [intervalHours, setIntervalHours] = React.useState("6");
  const [minute, setMinute] = React.useState("0");
  const [time, setTime] = React.useState("02:00");
  const [weekday, setWeekday] = React.useState("1");
  const [monthDay, setMonthDay] = React.useState("1");
  const [customCron, setCustomCron] = React.useState("0 2 * * *");
  const [timezone, setTimezone] = React.useState("Asia/Shanghai");
  const [placement, setPlacement] = React.useState("local_only");
  const [overflow, setOverflow] = React.useState(false);
  const [grace, setGrace] = React.useState("3600");
  const [missed, setMissed] = React.useState("skip");
  const [overlap, setOverlap] = React.useState("skip");
  const [maxRuntime, setMaxRuntime] = React.useState("0");
  const [enabled, setEnabled] = React.useState(true);
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    api
      .scanTemplates()
      .then((r) => {
        setTemplates(r.templates ?? []);
        if (!profileId) {
          const baseline = (r.templates ?? []).find((p) => p.name === "web-baseline") ?? r.templates?.[0];
          if (baseline) setProfileId(String(baseline.id));
        }
      })
      .catch((err) => toast.error((err as Error).message));
  }, [open, profileId]);

  React.useEffect(() => {
    if (!open) return;
    if (edit) {
      setName(edit.name);
      setTargets(scanTargets(edit.scope as Record<string, unknown>).join("\n"));
      setProfileId(String(edit.profile_id));
      const inferred = inferSchedule(edit.cron_expr);
      setMode(inferred.mode);
      setCustomCron(edit.cron_expr);
      if (inferred.intervalHours) setIntervalHours(inferred.intervalHours);
      if (inferred.minute) setMinute(inferred.minute);
      if (inferred.time) setTime(inferred.time);
      if (inferred.weekday) setWeekday(inferred.weekday);
      if (inferred.monthDay) setMonthDay(inferred.monthDay);
      setTimezone(edit.timezone);
      setPlacement(edit.node_placement);
      setOverflow(edit.allow_remote_overflow);
      setGrace(String(edit.grace_seconds));
      setMissed(edit.missed_policy);
      setOverlap(edit.overlap_policy);
      setMaxRuntime(String(edit.max_runtime_seconds));
      setEnabled(edit.enabled);
    } else {
      setName("");
      setTargets("");
      setMode("daily");
      setIntervalHours("6");
      setMinute("0");
      setTime("02:00");
      setWeekday("1");
      setMonthDay("1");
      setCustomCron("0 2 * * *");
      setTimezone("Asia/Shanghai");
      setPlacement("local_only");
      setOverflow(false);
      setGrace("3600");
      setMissed("skip");
      setOverlap("skip");
      setMaxRuntime("0");
      setEnabled(true);
    }
  }, [open, edit]);

  const cron = React.useMemo(() => {
    if (mode === "custom") return customCron.trim() || "0 2 * * *";
    const { hour, minute: minuteOfHour } = timeParts(time);
    if (mode === "interval") return `${minute} */${intervalHours} * * *`;
    if (mode === "daily") return `${minuteOfHour} ${hour} * * *`;
    if (mode === "weekly") return `${minuteOfHour} ${hour} * * ${weekday}`;
    return `${minuteOfHour} ${hour} ${monthDay} * *`;
  }, [mode, customCron, time, minute, intervalHours, weekday, monthDay]);

  const summary = React.useMemo(() => {
    if (mode === "custom") return t("Custom Cron");
    if (mode === "interval") {
      if (intervalHours === "1") {
        return t("Every hour at minute {minute}", { minute });
      }
      return t("Every {count} hours at minute {minute}", { count: intervalHours, minute });
    }
    if (mode === "daily") return t("Daily at {time}", { time });
    if (mode === "weekly") {
      return t("Weekly on {weekday} at {time}", {
        weekday: t(WEEKDAY_KEYS[Number(weekday)] ?? "Monday"),
        time,
      });
    }
    return t("Monthly on day {day} at {time}", { day: monthDay, time });
  }, [mode, intervalHours, minute, time, weekday, monthDay]);

  const selectMode = (next: ScheduleMode) => {
    if (next === "custom" && mode !== "custom") setCustomCron(cron);
    setMode(next);
  };

  const applyPreset = (next: {
    mode: ScheduleMode;
    intervalHours?: string;
    minute?: string;
    time?: string;
    weekday?: string;
    monthDay?: string;
  }) => {
    setMode(next.mode);
    if (next.intervalHours) setIntervalHours(next.intervalHours);
    if (next.minute) setMinute(next.minute);
    if (next.time) setTime(next.time);
    if (next.weekday) setWeekday(next.weekday);
    if (next.monthDay) setMonthDay(next.monthDay);
  };

  const submit = async () => {
    const scope = scopeFromLines(targets);
    if (!scope.root_domains.length && !scope.cidrs.length && !scope.ips.length && !scope.urls.length) {
      toast.error(t("Enter at least one target"));
      return;
    }
    if (!name.trim()) {
      toast.error(t("Name is required"));
      return;
    }
    const body = {
      name: name.trim(),
      profile_id: Number(profileId) || 0,
      scope,
      cron_expr: cron.trim(),
      timezone: timezone.trim(),
      node_placement: placement,
      allow_remote_overflow: placement === "local_first" && overflow,
      grace_seconds: Number(grace) || 0,
      missed_policy: missed,
      overlap_policy: overlap,
      max_runtime_seconds: Number(maxRuntime) || 0,
      enabled,
    };
    setBusy(true);
    try {
      if (edit) await api.scanUpdateSchedule(edit.id, body);
      else await api.scanCreateSchedule(body);
      toast.success(edit ? t("Schedule updated") : t("Schedule created"));
      onOpenChange(false);
      await onSaved();
    } catch (err) {
      toast.error((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const modes: { value: ScheduleMode; label: string }[] = [
    { value: "interval", label: t("Interval") },
    { value: "daily", label: t("Daily") },
    { value: "weekly", label: t("Weekly") },
    { value: "monthly", label: t("Monthly") },
    { value: "custom", label: t("Custom") },
  ];
  const presets: { label: string; value: Parameters<typeof applyPreset>[0] }[] = [
    { label: t("Every hour"), value: { mode: "interval", intervalHours: "1", minute: "0" } },
    { label: t("Every 6 hours"), value: { mode: "interval", intervalHours: "6", minute: "0" } },
    { label: t("Daily at 02:00"), value: { mode: "daily", time: "02:00" } },
    { label: t("Weekly on Monday at 09:00"), value: { mode: "weekly", weekday: "1", time: "09:00" } },
    { label: t("Monthly on day 1 at 03:00"), value: { mode: "monthly", monthDay: "1", time: "03:00" } },
  ];
  const intervalOptions = INTERVAL_HOURS.includes(intervalHours) ? INTERVAL_HOURS : [intervalHours, ...INTERVAL_HOURS];
  const minuteOptions = MINUTE_STEPS.includes(minute) ? MINUTE_STEPS : [minute, ...MINUTE_STEPS];

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>{edit ? t("Edit scan schedule") : t("New scan schedule")}</DialogTitle>
          <DialogDescription>
            {t(
              "Choose a recurring time or use advanced Cron in an IANA timezone. The schedule creates jobs; execution still uses the same lease queue and node placement.",
            )}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="grid gap-1.5">
              <Label>{t("Name")}</Label>
              <Input value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            <div className="grid gap-1.5">
              <Label>{t("Workflow")}</Label>
              <Select value={profileId} onValueChange={setProfileId}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {templates.map((p) => (
                    <SelectItem key={p.id} value={String(p.id)}>
                      {p.name} v{p.version}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          <div className="grid gap-1.5">
            <Label>{t("Targets (one per line)")}</Label>
            <Textarea
              value={targets}
              onChange={(e) => setTargets(e.target.value)}
              rows={6}
              className="font-mono text-xs"
            />
          </div>
          <div className="rounded-xl border bg-muted/20 p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <CalendarClockIcon className="size-4 text-primary" />
                <span className="font-medium text-sm">{t("Run frequency")}</span>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-[10px] text-muted-foreground uppercase tracking-wide">{t("Quick presets")}</span>
                {presets.map((preset) => (
                  <Button
                    key={preset.label}
                    type="button"
                    variant="secondary"
                    size="xs"
                    onClick={() => applyPreset(preset.value)}
                  >
                    {preset.label}
                  </Button>
                ))}
              </div>
            </div>

            <div className="mt-3 grid grid-cols-2 gap-1.5 sm:grid-cols-5">
              {modes.map((item) => (
                <Button
                  key={item.value}
                  type="button"
                  variant={mode === item.value ? "default" : "outline"}
                  size="sm"
                  onClick={() => selectMode(item.value)}
                >
                  {item.label}
                </Button>
              ))}
            </div>

            <div className={["mt-3 grid gap-3", mode === "daily" ? "sm:grid-cols-2" : "sm:grid-cols-3"].join(" ")}>
              {mode === "interval" && (
                <>
                  <div className="grid gap-1.5">
                    <Label>{t("Every N hours")}</Label>
                    <Select value={intervalHours} onValueChange={setIntervalHours}>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {intervalOptions.map((value) => (
                          <SelectItem key={value} value={value}>
                            {value}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  <div className="grid gap-1.5">
                    <Label>{t("At minute")}</Label>
                    <Select value={minute} onValueChange={setMinute}>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {minuteOptions.map((value) => (
                          <SelectItem key={value} value={value}>
                            {value}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                </>
              )}
              {mode === "weekly" && (
                <div className="grid gap-1.5">
                  <Label>{t("Weekday")}</Label>
                  <Select value={weekday} onValueChange={setWeekday}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {WEEKDAYS.map((value) => (
                        <SelectItem key={value} value={value}>
                          {t(WEEKDAY_KEYS[Number(value)] ?? "Monday")}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}
              {mode === "monthly" && (
                <div className="grid gap-1.5">
                  <Label>{t("Day of month")}</Label>
                  <Select value={monthDay} onValueChange={setMonthDay}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {MONTH_DAYS.map((value) => (
                        <SelectItem key={value} value={value}>
                          {value}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}
              {(mode === "daily" || mode === "weekly" || mode === "monthly") && (
                <div className="grid gap-1.5">
                  <Label>{t("Time of day")}</Label>
                  <Input type="time" value={time} onChange={(e) => setTime(e.target.value || "02:00")} />
                </div>
              )}
              {mode === "custom" && (
                <div className="grid gap-1.5 sm:col-span-2">
                  <Label>{t("Cron expression")}</Label>
                  <Input
                    value={customCron}
                    onChange={(e) => setCustomCron(e.target.value)}
                    className="font-mono"
                    placeholder="0 2 * * *"
                  />
                  <p className="text-[10px] text-muted-foreground">
                    {t("Use five fields: minute hour day month weekday.")}
                  </p>
                </div>
              )}
              <div className="grid gap-1.5">
                <Label>{t("Timezone")}</Label>
                <Input
                  value={timezone}
                  onChange={(e) => setTimezone(e.target.value)}
                  className="font-mono"
                  placeholder="Asia/Shanghai"
                />
              </div>
            </div>

            <div className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-md border bg-background/60 px-3 py-2">
              <span className="flex items-center gap-1.5 text-xs">
                <CalendarClockIcon className="size-3.5 text-primary" />
                <span className="font-medium">{summary}</span>
              </span>
              <code className="font-mono text-[10px] text-muted-foreground">{cron}</code>
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="grid gap-1.5">
              <Label>{t("Node placement")}</Label>
              <Select value={placement} onValueChange={setPlacement}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="local_only">{t("Local node only")}</SelectItem>
                  <SelectItem value="local_first">{t("Local first")}</SelectItem>
                  <SelectItem value="auto">{t("Any online node")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-1.5">
              <Label>{t("Grace seconds")}</Label>
              <Input type="number" value={grace} onChange={(e) => setGrace(e.target.value)} />
            </div>
          </div>
          {placement === "local_first" && (
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={overflow} onCheckedChange={(v) => setOverflow(v === true)} />
              {t("Allow remote overflow when the local node is busy or offline")}
            </label>
          )}
          <div className="grid gap-3 sm:grid-cols-3">
            <div className="grid gap-1.5">
              <Label>{t("Missed policy")}</Label>
              <Select value={missed} onValueChange={setMissed}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="skip">{t("Skip missed runs")}</SelectItem>
                  <SelectItem value="catch_up_once">{t("Catch up once")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-1.5">
              <Label>{t("Overlap policy")}</Label>
              <Select value={overlap} onValueChange={setOverlap}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="skip">{t("Skip while running")}</SelectItem>
                  <SelectItem value="queue_one">{t("Queue one")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-1.5">
              <Label>{t("Max runtime seconds")}</Label>
              <Input type="number" value={maxRuntime} onChange={(e) => setMaxRuntime(e.target.value)} />
            </div>
          </div>
          <label className="flex items-center gap-2 text-sm">
            <Checkbox checked={enabled} onCheckedChange={(v) => setEnabled(v === true)} />
            {t("Enabled")}
          </label>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
            {t("Cancel")}
          </Button>
          <Button onClick={() => void submit()} disabled={busy}>
            {busy ? t("Saving…") : t("Save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function HistoryDialog({
  schedule,
  onOpenChange,
}: {
  schedule: ScanSchedule | null;
  onOpenChange: (open: boolean) => void;
}) {
  const [runs, setRuns] = React.useState<ScanScheduleRun[]>([]);
  const [loading, setLoading] = React.useState(false);
  React.useEffect(() => {
    if (!schedule) return;
    setLoading(true);
    api
      .scanScheduleRuns(schedule.id)
      .then((r) => setRuns(r.runs ?? []))
      .catch((err) => toast.error((err as Error).message))
      .finally(() => setLoading(false));
  }, [schedule]);
  return (
    <Dialog open={!!schedule} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("Run history: {name}", { name: schedule?.name ?? "" })}</DialogTitle>
          <DialogDescription>
            {t("Each occurrence is audited once, including skipped and blocked slots.")}
          </DialogDescription>
        </DialogHeader>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("Scheduled for")}</TableHead>
              <TableHead>{t("State")}</TableHead>
              <TableHead>{t("Job")}</TableHead>
              <TableHead>{t("Reason")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {runs.map((run) => (
              <TableRow key={run.id}>
                <TableCell>
                  <ScanTime value={run.scheduled_for} className="text-xs text-foreground" />
                </TableCell>
                <TableCell>
                  <Badge variant="outline" className="text-[10px]">
                    {run.state}
                  </Badge>
                </TableCell>
                <TableCell>
                  {run.job_id ? (
                    <Link
                      href={`/scan/jobs/detail?id=${run.job_id}`}
                      className="font-mono text-primary text-xs hover:underline"
                    >
                      #{run.job_id}
                    </Link>
                  ) : (
                    "—"
                  )}
                </TableCell>
                <TableCell className="max-w-[260px] truncate text-xs text-muted-foreground" title={run.reason}>
                  {run.reason || "—"}
                </TableCell>
              </TableRow>
            ))}
            {!loading && runs.length === 0 && (
              <TableRow>
                <TableCell colSpan={4} className="py-8 text-center text-muted-foreground text-sm">
                  {t("No runs yet.")}
                </TableCell>
              </TableRow>
            )}
            {loading && (
              <TableRow>
                <TableCell colSpan={4} className="py-8 text-center text-muted-foreground text-sm">
                  {t("Loading…")}
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </DialogContent>
    </Dialog>
  );
}
