"""Embedded GNOME DisplayConfig helper. Never guess a CRTC ID or LUT size."""
import json
import sys

from gi.repository import Gio, GLib

bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
interface = "org.gnome.Mutter.DisplayConfig"


def call(method, args=None):
    return bus.call_sync(interface, "/org/gnome/Mutter/DisplayConfig", interface,
                         method, args, None, Gio.DBusCallFlags.NONE, 1500, None).unpack()


def read(crtc):
    return [list(channel) for channel in call("GetCrtcGamma", GLib.Variant("(uu)", (serial, crtc)))]


serial, crtcs, *_ = call("GetResources")
active = {str(row[1]): row[0] for row in crtcs if row[6] >= 0 and row[4] > 0 and row[5] > 0}
mode = sys.argv[1]
if mode == "snapshot":
    json.dump({key: read(idx) for key, idx in active.items()}, sys.stdout)
else:
    target = sys.argv[2]
    original = json.load(sys.stdin)
    crtc = active[target]
    current = read(crtc)
    if mode == "blackout":
        if current != original:
            raise RuntimeError("display gamma changed during setup")
        desired = [[0] * len(channel) for channel in original]
    elif mode == "restore":
        # A compositor/colour manager may already have restored this output.
        # Only the zero LUT belongs to us. Preserve a newer calibration.
        if any(any(channel) for channel in current):
            sys.exit(0)
        desired = original
    else:
        raise ValueError("unknown gamma operation")
    if current != desired:
        args = GLib.Variant("(uuaqaqaq)", (serial, crtc, *desired))
        call("SetCrtcGamma", args)
        if read(crtc) != desired:
            raise RuntimeError("display did not confirm gamma change")
