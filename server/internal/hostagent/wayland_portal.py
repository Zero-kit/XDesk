"""Embedded Gio portal client. FD 3 is a private SOCK_SEQPACKET to the host."""
import array
import math
import os
import secrets
import socket
import struct
import sys
import tempfile
import threading
from gi.repository import Gio, GLib

bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
root = "/org/freedesktop/portal/desktop"
dest = "org.freedesktop.portal.Desktop"
rd = "org.freedesktop.portal.RemoteDesktop"
sc = "org.freedesktop.portal.ScreenCast"
sock = socket.socket(fileno=3)
sender = bus.get_unique_name()[1:].replace(".", "_")
loop = GLib.MainLoop()
send_lock = threading.Lock()
revoked = False
input_packet = struct.Struct("<cdd")


def send_packet(data, ancillary=()):
    with send_lock:
        if not revoked:
            sock.sendmsg([data], ancillary)


def revoke(*_):
    global revoked
    # Wake both a pending authorization request and the live input reader.
    with send_lock:
        if not revoked:
            revoked = True
            try:
                sock.send(b"DENIED")
            except OSError:
                pass
            try:
                sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
    loop.quit()


def properties(interface):
    try:
        args = GLib.Variant("(s)", (interface,))
        return bus.call_sync(dest, root, "org.freedesktop.DBus.Properties", "GetAll",
                             args, None, Gio.DBusCallFlags.NONE, 2000, None).unpack()[0]
    except GLib.Error:
        return {}


def token():
    return "xdesk_" + secrets.token_hex(12)


def request(interface, method, signature, values, options):
    handle = token()
    options["handle_token"] = GLib.Variant("s", handle)
    path = root + "/request/" + sender + "/" + handle
    result = []

    def response(conn, name, obj, iface, signal, args):
        result.append(args.unpack())
        loop.quit()

    sub = bus.signal_subscribe(dest, "org.freedesktop.portal.Request", "Response", path,
                               None, Gio.DBusSignalFlags.NONE, response)
    try:
        args = GLib.Variant(signature, (*values, options))
        bus.call_sync(dest, root, interface, method, args, None, Gio.DBusCallFlags.NONE, 5000, None)
        loop.run()
    except GLib.Error:
        # A portal can return a D-Bus error instead of a Response signal.
        # Never proceed to a less restricted source after a denied request.
        revoke()
        raise
    finally:
        bus.signal_unsubscribe(sub)
    if not result or revoked:
        sys.exit(1)
    code, data = result[0]
    if code:
        if "restore_token" in restore:
            try:
                os.unlink(saved)
            except OSError:
                pass
        revoke()
        sys.exit(1)
    return data


def notify(method, signature, *values):
    message = Gio.DBusMessage.new_method_call(dest, root, rd, method)
    message.set_flags(Gio.DBusMessageFlags.NO_REPLY_EXPECTED)
    message.set_body(GLib.Variant("(oa{sv}" + signature + ")", (session, {}, *values)))
    bus.send_message(message, Gio.DBusSendMessageFlags.NONE)


def pipewire_remote():
    args = GLib.Variant("(oa{sv})", (session, {}))
    reply, files = bus.call_with_unix_fd_list_sync(dest, root, sc, "OpenPipeWireRemote",
                 args, None, Gio.DBusCallFlags.NONE, 3000, None, None)
    fd = files.get(reply.unpack()[0])
    try:
        send_packet(b"F", [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array("i", [fd]))])
    finally:
        os.close(fd)


def send_remote():
    try:
        pipewire_remote()
    except (GLib.Error, OSError):
        # The compositor may reject a second metadata-only connection.
        # Leave the existing video and input grants intact.
        try:
            send_packet(b"E")
        except OSError:
            pass


remote = properties(rd)
screen = properties(sc)
requested = remote.get("AvailableDeviceTypes", 0) & 3
owner = rd if requested else sc
persist = remote.get("version", 0) >= 2 if requested else screen.get("version", 0) >= 4
settings = os.environ.get("XDG_CONFIG_HOME") or os.path.expanduser("~/.config")
folder = os.path.join(settings, "xdesk")
saved = os.path.join(folder, "wayland_remote_token" if requested else "wayland_restore_token")
restore = {}
if persist:
    restore["persist_mode"] = GLib.Variant("u", 2)
    try:
        with open(saved, encoding="utf-8") as f:
            value = f.read(4096).strip()
        if value:
            restore["restore_token"] = GLib.Variant("s", value)
    except OSError:
        pass

session = request(owner, "CreateSession", "(a{sv})", (),
                  {"session_handle_token": GLib.Variant("s", token())})["session_handle"]
bus.signal_subscribe(dest, "org.freedesktop.portal.Session", "Closed", session,
                     None, Gio.DBusSignalFlags.NONE, revoke)
bus.signal_subscribe("org.freedesktop.DBus", "org.freedesktop.DBus", "NameOwnerChanged",
                     "/org/freedesktop/DBus", dest, Gio.DBusSignalFlags.NONE, revoke)
bus.connect("closed", revoke)
if requested:
    request(rd, "SelectDevices", "(oa{sv})", (session,),
            {"types": GLib.Variant("u", requested), **restore})
sources = {"types": GLib.Variant("u", 1)}
if not requested:
    sources.update(restore)
available = screen.get("AvailableCursorModes", 0)
cursor = 2 if sys.argv[1] in ("1", "overlay") else 1
if sys.argv[1] in ("metadata", "overlay") and requested & 2 and available & 4:
    cursor = 4
if not (available & cursor):
    cursor = 2 if available & 2 else 1
if available & cursor:
    sources["cursor_mode"] = GLib.Variant("u", cursor)
request(sc, "SelectSources", "(oa{sv})", (session,), sources)
result = request(owner, "Start", "(osa{sv})", (session, ""), {})
streams = result.get("streams")
if not streams:
    revoke()
    sys.exit("Wayland portal returned no screen streams")
node, info = streams[0]
width, height = info.get("size", (0, 0))
granted = result.get("devices", 0) & requested
if width < 1 or height < 1:
    granted &= ~2
if persist and result.get("restore_token"):
    try:
        os.makedirs(folder, mode=0o700, exist_ok=True)
        with tempfile.NamedTemporaryFile("w", dir=folder, delete=False) as f:
            f.write(result["restore_token"])
        os.replace(f.name, saved)
    except OSError:
        pass

send_packet(f"{node} {granted} {cursor}".encode("ascii"))
threading.Thread(target=loop.run, daemon=True).start()
while True:
    # Read an extra byte to detect oversized SOCK_SEQPACKET records.
    data = sock.recv(input_packet.size + 1)
    if not data:
        break
    if data == b"F":
        # The host serializes descriptor requests. The input loop must
        # remain responsive during a potentially slow portal round-trip.
        threading.Thread(target=send_remote, daemon=True).start()
        continue
    if len(data) != input_packet.size:
        continue
    kind, x, y = input_packet.unpack(data)
    if not math.isfinite(x) or not math.isfinite(y):
        continue
    if kind == b"K" and granted & 1:
        notify("NotifyKeyboardKeysym", "iu", int(x), int(y))
    elif granted & 2:
        if kind == b"A":
            notify("NotifyPointerMotionAbsolute", "udd", node, x * (width - 1), y * (height - 1))
        elif kind == b"R":
            notify("NotifyPointerMotion", "dd", x, y)
        elif kind == b"B":
            notify("NotifyPointerButton", "iu", int(x), int(y))
        elif kind == b"W":
            if y:
                notify("NotifyPointerAxisDiscrete", "ui", 0, -int(y / 120))
            if x:
                notify("NotifyPointerAxisDiscrete", "ui", 1, int(x / 120))
