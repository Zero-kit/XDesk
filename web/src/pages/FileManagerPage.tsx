import { useEffect, useRef } from "react";
import { FileManager } from "../components/headless/FileManager";
import { ToolFrame, useToolToast } from "../components/headless/ToolFrame";
import { TransferTray } from "../components/TransferTray";
import { useHeadlessSession } from "../hooks/useHeadlessSession";
import { useRemoteFileBrowser } from "../hooks/useRemoteFileBrowser";
import type { FilePacket } from "../lib/fileProtocol";
import type { HeadlessPageProps } from "./headlessTypes";

export function FileManagerPage(props: HeadlessPageProps) {
  const notice = useToolToast();
  const receive = useRef<(packet: FilePacket) => void>();
  const files = useHeadlessSession({
    deviceId: props.device.id,
    initialMode: "files",
    onControlPacket: (pkt) => receive.current?.(pkt as FilePacket),
  });
  const fs = useRemoteFileBrowser({ sendCtrl: files.sendCtrl, buffered: files.buffered, showToast: notice.notify });
  receive.current = fs.receive;
  useEffect(() => {
    if (files.status === "connected") fs.requestFSList(fs.fsPath);
    else fs.queue.reset();
  }, [files.status]);

  return (
    <ToolFrame {...props} {...notice} status={files.status} reconnect={files.reconnect} remoteOS={files.remoteOS}>
      <FileManager
        fs={fs}
        deviceOs={files.remoteOS || props.device.os}
        connected={files.status === "connected"}
        error={files.status === "error" ? files.error : fs.fsError}
        notify={notice.notify}
      />
      <TransferTray queue={fs.queue} docked />
    </ToolFrame>
  );
}
