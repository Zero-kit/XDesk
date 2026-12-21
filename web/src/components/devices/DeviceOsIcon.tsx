import { Laptop, Monitor, Server, Smartphone } from "lucide-react";
import { formatOsName, isMobileOs } from "../../lib/deviceOs";

export function DeviceOsIcon({ os, className = "h-5 w-5 shrink-0" }: { os: string; className?: string }) {
  const name = formatOsName(os);
  const Icon = isMobileOs(name) ? Smartphone : /mac/i.test(name) ? Laptop : /linux/i.test(name) ? Server : Monitor;
  return <Icon className={className} aria-hidden="true" />;
}
