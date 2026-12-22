import { useEffect, useReducer, useState } from "react";
import { Transfers } from "../lib/transfers";

export interface TransferChannel {
  sendCtrl: (jsonText: string) => boolean;
  buffered: () => number;
}

export function useTransfers({ sendCtrl, buffered }: TransferChannel) {
  const [queue] = useState(() => new Transfers());
  const [, redraw] = useReducer((x) => x + 1, 0);

  queue.send = sendCtrl;
  queue.buffered = buffered;
  useEffect(() => {
    queue.changed = redraw;
    return () => {
      queue.changed = () => {};
      queue.dispose();
    };
  }, [queue]);

  return queue;
}
