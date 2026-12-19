"use client";

import * as React from "react";

import {
  BookmarkIcon,
  ChevronDownIcon,
  LoaderCircleIcon,
  PencilIcon,
  PlusIcon,
  StarIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { api } from "@/lib/api";
import type { AssetPlane, AssetSavedView } from "@/lib/types";
import { cn } from "@/lib/utils";

import { planeText } from "./asset-plane-i18n";

export type AssetViewQuery = Record<string, unknown>;

function assetViewError(error: unknown): string {
  return String((error as Error)?.message ?? error);
}

export function AssetViewsMenu({
  plane,
  canOperate,
  currentQuery,
  onApply,
  autoApplyDefault = false,
}: {
  plane: AssetPlane;
  canOperate: boolean;
  currentQuery: AssetViewQuery;
  onApply: (view: AssetSavedView) => void;
  autoApplyDefault?: boolean;
}) {
  const [views, setViews] = React.useState<AssetSavedView[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [mutating, setMutating] = React.useState(false);
  const [saveOpen, setSaveOpen] = React.useState(false);
  const [renameTarget, setRenameTarget] = React.useState<AssetSavedView | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<AssetSavedView | null>(null);
  const [name, setName] = React.useState("");
  const [makeDefault, setMakeDefault] = React.useState(false);
  const autoAppliedRef = React.useRef<AssetPlane | null>(null);

  const reload = React.useCallback(async () => {
    setLoading(true);
    try {
      const result = await api.assetViews(plane);
      setViews(result.items);
    } catch (error) {
      setViews([]);
      toast.error(planeText("加载视图失败：", "Failed to load views: ") + assetViewError(error));
    } finally {
      setLoading(false);
    }
  }, [plane]);

  React.useEffect(() => {
    setViews([]);
    void reload();
  }, [reload]);

  React.useEffect(() => {
    if (!autoApplyDefault || loading || autoAppliedRef.current === plane) return;
    autoAppliedRef.current = plane;
    const preferred = views.find((view) => view.is_default);
    if (preferred) onApply(preferred);
  }, [autoApplyDefault, loading, onApply, plane, views]);

  const openSave = () => {
    setName(planeText("新视图", "New view"));
    setMakeDefault(false);
    setSaveOpen(true);
  };

  const openRename = (view: AssetSavedView) => {
    setName(view.name);
    setRenameTarget(view);
  };

  const saveView = async () => {
    if (!canOperate || mutating) return;
    const trimmed = name.trim();
    if (!trimmed) {
      toast.error(planeText("请输入视图名称", "Enter a view name"));
      return;
    }
    setMutating(true);
    try {
      await api.createAssetView({
        plane,
        name: trimmed,
        query_json: currentQuery,
        is_default: makeDefault,
      });
      toast.success(planeText("视图已保存", "View saved"));
      setSaveOpen(false);
      await reload();
    } catch (error) {
      toast.error(planeText("保存视图失败：", "Failed to save view: ") + assetViewError(error));
    } finally {
      setMutating(false);
    }
  };

  const renameView = async () => {
    if (!renameTarget || mutating) return;
    const trimmed = name.trim();
    if (!trimmed) {
      toast.error(planeText("请输入视图名称", "Enter a view name"));
      return;
    }
    setMutating(true);
    try {
      await api.updateAssetView(renameTarget.id, { name: trimmed });
      toast.success(planeText("视图已重命名", "View renamed"));
      setRenameTarget(null);
      await reload();
    } catch (error) {
      toast.error(planeText("重命名失败：", "Rename failed: ") + assetViewError(error));
    } finally {
      setMutating(false);
    }
  };

  const toggleDefault = async (view: AssetSavedView) => {
    if (!canOperate || mutating) return;
    setMutating(true);
    try {
      await api.updateAssetView(view.id, { is_default: !view.is_default });
      await reload();
    } catch (error) {
      toast.error(planeText("更新默认视图失败：", "Failed to update default: ") + assetViewError(error));
    } finally {
      setMutating(false);
    }
  };

  const deleteView = async () => {
    if (!deleteTarget || mutating) return;
    setMutating(true);
    try {
      await api.deleteAssetView(deleteTarget.id);
      toast.success(planeText("视图已删除", "View deleted"));
      setDeleteTarget(null);
      await reload();
    } catch (error) {
      toast.error(planeText("删除视图失败：", "Failed to delete view: ") + assetViewError(error));
    } finally {
      setMutating(false);
    }
  };

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="outline" size="sm" className="h-8 gap-1.5">
            <BookmarkIcon className="size-3.5" />
            {planeText("视图", "Views")}
            <ChevronDownIcon className="size-3 opacity-60" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-72 p-1.5">
          <DropdownMenuLabel className="flex items-center justify-between">
            <span>{planeText("个人视图", "Personal views")}</span>
            {loading && <LoaderCircleIcon className="size-3.5 animate-spin" />}
          </DropdownMenuLabel>
          {!loading && views.length === 0 && (
            <div className="px-2 py-3 text-muted-foreground text-xs">
              {planeText("暂无保存视图", "No saved views yet")}
            </div>
          )}
          <div className="max-h-72 space-y-0.5 overflow-y-auto">
            {views.map((view) => (
              <div key={view.id} className="group flex items-center gap-1 rounded-md px-1 py-0.5 hover:bg-accent">
                <button
                  type="button"
                  className="flex min-w-0 flex-1 items-center gap-2 rounded px-1.5 py-1 text-left text-sm"
                  onClick={() => {
                    onApply(view);
                  }}
                >
                  <StarIcon
                    className={cn(
                      "size-3.5 shrink-0",
                      view.is_default ? "fill-amber-400 text-amber-500" : "text-muted-foreground/45",
                    )}
                  />
                  <span className="truncate">{view.name}</span>
                </button>
                {canOperate && (
                  <div className="flex shrink-0 items-center">
                    <Button
                      variant="ghost"
                      size="icon"
                      className="size-6"
                      disabled={mutating}
                      title={
                        view.is_default ? planeText("取消默认", "Unset default") : planeText("设为默认", "Set default")
                      }
                      onClick={() => void toggleDefault(view)}
                    >
                      <StarIcon className="size-3.5" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      className="size-6"
                      disabled={mutating}
                      title={planeText("重命名", "Rename")}
                      onClick={() => openRename(view)}
                    >
                      <PencilIcon className="size-3.5" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      className="size-6 text-muted-foreground hover:text-destructive"
                      disabled={mutating}
                      title={planeText("删除", "Delete")}
                      onClick={() => setDeleteTarget(view)}
                    >
                      <Trash2Icon className="size-3.5" />
                    </Button>
                  </div>
                )}
              </div>
            ))}
          </div>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            disabled={!canOperate || mutating}
            onSelect={(event) => {
              event.preventDefault();
              openSave();
            }}
          >
            <PlusIcon className="size-3.5" />
            {planeText("保存当前视图", "Save current view")}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <Dialog open={saveOpen} onOpenChange={(open) => !mutating && setSaveOpen(open)}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{planeText("保存当前视图", "Save current view")}</DialogTitle>
            <DialogDescription>
              {planeText(
                "保存当前筛选、排序与列配置；视图仅你可见。",
                "Save the current filters, sort and columns. Views are private.",
              )}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <Input
              value={name}
              maxLength={40}
              autoFocus
              placeholder={planeText("视图名称", "View name")}
              onChange={(event) => setName(event.target.value)}
            />
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={makeDefault} onCheckedChange={(checked) => setMakeDefault(checked === true)} />
              {planeText("打开此资产域时默认应用", "Apply by default when opening this plane")}
            </label>
          </div>
          <DialogFooter>
            <Button variant="outline" disabled={mutating} onClick={() => setSaveOpen(false)}>
              {planeText("取消", "Cancel")}
            </Button>
            <Button disabled={mutating} onClick={() => void saveView()}>
              {mutating && <LoaderCircleIcon className="size-4 animate-spin" />}
              {planeText("保存", "Save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={renameTarget !== null} onOpenChange={(open) => !open && !mutating && setRenameTarget(null)}>
        <DialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>{planeText("重命名视图", "Rename view")}</DialogTitle>
          </DialogHeader>
          <Input value={name} maxLength={40} autoFocus onChange={(event) => setName(event.target.value)} />
          <DialogFooter>
            <Button variant="outline" disabled={mutating} onClick={() => setRenameTarget(null)}>
              {planeText("取消", "Cancel")}
            </Button>
            <Button disabled={mutating} onClick={() => void renameView()}>
              {mutating && <LoaderCircleIcon className="size-4 animate-spin" />}
              {planeText("保存", "Save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={deleteTarget !== null} onOpenChange={(open) => !open && !mutating && setDeleteTarget(null)}>
        <DialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>{planeText("删除视图", "Delete view")}</DialogTitle>
            <DialogDescription>
              {planeText(`确定删除“${deleteTarget?.name ?? ""}”吗？`, `Delete “${deleteTarget?.name ?? ""}”?`)}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" disabled={mutating} onClick={() => setDeleteTarget(null)}>
              {planeText("取消", "Cancel")}
            </Button>
            <Button variant="destructive" disabled={mutating} onClick={() => void deleteView()}>
              {mutating && <LoaderCircleIcon className="size-4 animate-spin" />}
              {planeText("删除", "Delete")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
