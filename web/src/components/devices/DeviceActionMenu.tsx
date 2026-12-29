import {
  ArrowLeftRight, KeyRound, Download, Info, MoreHorizontal, PanelsTopLeft, Pencil, Power,
  RotateCw, SlidersHorizontal, Star, Tag, Trash2,
} from "lucide-react";
import { tr } from "../../i18n/index.ts";
import type { DeviceUpdatePolicy } from "../../lib/api";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "../ui";
import { canScheduleUpdate } from "./updateTaskActions";

interface DeviceActionMenuProps {
  menuOpen: boolean;
  savingEdit: boolean;
  favorite?: boolean;
  canUseWorkspace: boolean;
  canManageForwarding: boolean;
  canRemoteManage: boolean;
  updateStatus?: DeviceUpdatePolicy["latest_update_task_status"];
  onMenuChange: (open: boolean) => void;
  onToggleFavorite?: () => void;
  onDetails: () => void;
  onPair: () => void;
  onRename: () => void;
  onEditMeta: () => void;
  onOpenTool: (tool: "workspace" | "port_forward") => void;
  onUpdatePolicy: () => void;
  onRequestCommand: (action: "update" | "reboot" | "shutdown") => void;
  onRequestDelete: () => void;
}

export function DeviceActionMenu({
  menuOpen, savingEdit, favorite, canUseWorkspace, canManageForwarding, canRemoteManage,
  updateStatus, onMenuChange, onToggleFavorite, onDetails, onPair, onRename, onEditMeta, onOpenTool,
  onUpdatePolicy, onRequestCommand, onRequestDelete,
}: DeviceActionMenuProps) {
  return (
    <DropdownMenu open={menuOpen} onOpenChange={onMenuChange}>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={tr("deviceActions")} data-tip={tr("deviceActions")}
          className="p-1 rounded-md hover:bg-muted text-muted-foreground"
        >
          <MoreHorizontal className="w-4 h-4 text-muted-foreground" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-44 min-w-0 shadow-lg [&>[role=menuitem]]:justify-start [&>[role=menuitem]]:gap-2.5">
        <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("device")}</small>
        {onToggleFavorite && <DropdownMenuItem onClick={onToggleFavorite}>
          <Star className={`w-3.5 h-3.5 shrink-0 text-muted-foreground  ${favorite ? "fill-current" : ""}`} />
          <span>{tr(favorite ? "unstarDevice" : "starDevice")}</span>
        </DropdownMenuItem>}
        <DropdownMenuItem onClick={onPair}>
          <KeyRound className="size-3.5 shrink-0 text-muted-foreground" />
          <span>{tr("pairDevice")}</span>
        </DropdownMenuItem>
        <DropdownMenuItem onClick={onDetails}>
          <Info className="size-3.5 shrink-0 text-muted-foreground" />
          <span>{tr("deviceDetails")}</span>
        </DropdownMenuItem>
        <DropdownMenuItem disabled={savingEdit} onClick={onRename}>
          <Pencil className="w-3.5 h-3.5 shrink-0 text-muted-foreground" />
          <span>{tr("rename")}</span>
        </DropdownMenuItem>
        <DropdownMenuItem disabled={savingEdit} onClick={onEditMeta}>
          <Tag className="w-3.5 h-3.5 shrink-0 text-muted-foreground" />
          <span>{tr("groupNotes")}</span>
        </DropdownMenuItem>
        {(canUseWorkspace || canManageForwarding) && (
          <>
            <DropdownMenuSeparator />
            <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("deviceTools")}</small>
          </>
        )}
        {canUseWorkspace && (
          <DropdownMenuItem onClick={() => onOpenTool("workspace")}>
            <PanelsTopLeft className="w-3.5 h-3.5 shrink-0 text-muted-foreground" />
            <span data-tip={tr("workspaceHint")}>{tr("displaysApps")}</span>
          </DropdownMenuItem>
        )}
        {canManageForwarding && (
          <DropdownMenuItem onClick={() => onOpenTool("port_forward")}>
            <ArrowLeftRight className="size-3.5 shrink-0 text-muted-foreground" />
            <span>{tr("portForward")}</span>
          </DropdownMenuItem>
        )}
        <DropdownMenuSeparator />
        <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("maintenance")}</small>
        <DropdownMenuItem onClick={onUpdatePolicy}>
          <SlidersHorizontal className="w-3.5 h-3.5 shrink-0 text-muted-foreground" />
          <span>{tr("updateChannel")}</span>
        </DropdownMenuItem>
        {canRemoteManage && (
          <DropdownMenuItem onClick={() => {
            if (canScheduleUpdate(updateStatus)) onRequestCommand("update");
            else onUpdatePolicy();
          }}>
            <Download className="w-3.5 h-3.5 shrink-0 text-muted-foreground" />
            <span>{tr("remoteUpdate")}</span>
          </DropdownMenuItem>
        )}
        <DropdownMenuSeparator />
        <small className="block px-2 pt-1 pb-0.5 opacity-60">{tr("dangerZone")}</small>
        {canRemoteManage && (
          <>
            <DropdownMenuItem danger onClick={() => onRequestCommand("reboot")}>
              <RotateCw className="w-3.5 h-3.5 shrink-0" />
              {tr("restart")}
            </DropdownMenuItem>
            <DropdownMenuItem danger onClick={() => onRequestCommand("shutdown")}>
              <Power className="w-3.5 h-3.5 shrink-0" />
              {tr("shutDown")}
            </DropdownMenuItem>
          </>
        )}
        <DropdownMenuItem danger onClick={onRequestDelete}>
          <Trash2 className="w-3.5 h-3.5 shrink-0" />
          {tr("removeDevice")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
