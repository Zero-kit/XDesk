"""Keep all video in GStreamer. FD 3 is the portal remote, FD 4 is control."""
import gi
import socket
import struct
import sys
import threading

gi.require_version("Gst", "1.0")
from gi.repository import GLib, Gst

Gst.init(None)
if len(sys.argv) < 3:
    sys.exit("missing GStreamer capture pipeline")
control = socket.socket(fileno=4)
try:
    pipeline = Gst.parse_launch(" ".join(sys.argv[2:]))
except GLib.Error as exc:
    sys.exit(f"invalid GStreamer capture pipeline: {exc}")
if not isinstance(pipeline, Gst.Pipeline):
    sys.exit("GStreamer capture requires a pipeline")
# A PipeWire provider clock can stall for over a second across a pause.
# Use GStreamer's system clock even on old pipewiresrc without provide-clock.
pipeline.use_clock(Gst.SystemClock.obtain())
def require_element(name, prop):
    element = pipeline.get_by_name(name)
    if element is None or element.find_property(prop) is None:
        sys.exit(f"GStreamer capture pipeline requires '{name}' with property '{prop}'")
    return element


gate = require_element("gate", "drop")
limiter = require_element("rate", "max-rate")
encoder = require_element("encoder", "bitrate")
if not (encoder.find_property("bitrate").flags & Gst.PARAM_MUTABLE_PLAYING):
    sys.exit("x264enc has no live bitrate control")

# No source can touch FD 3 until the host has acknowledged this handshake.
# Earlier failures let gst-launch use the same unopened remote.
control.send(b"R")
if control.recv(1) != b"R":
    sys.exit("capture cancelled")

loop = GLib.MainLoop()
sequence = 0


def request_keyframe():
    global sequence
    # Use the standard typed event so no GstVideo typelib is required.
    sequence += 1
    fields, _ = Gst.Structure.from_string(
        "GstForceKeyUnit, running-time=(guint64)18446744073709551615, "
        "all-headers=(boolean)true, count=(uint)%d;" % sequence)
    event = Gst.Event.new_custom(Gst.EventType.CUSTOM_UPSTREAM, fields)
    encoder.get_static_pad("src").send_event(event)


# Changing videorate to 1 Hz also delays resume until its next clock tick.
# Close a native valve before conversion and encode after one frame instead.
# No per-buffer Python work in the foreground or on dropped frames.
gate_lock = threading.Lock()
hidden = False
armed = False
timer = 0


def close_after_one(_, __):
    global armed
    with gate_lock:
        if hidden:
            gate.set_property("drop", True)
        armed = False
    return Gst.PadProbeReturn.REMOVE


def pulse():
    global armed
    with gate_lock:
        if not armed:
            armed = True
            gate.get_static_pad("src").add_probe(Gst.PadProbeType.BUFFER, close_after_one)
        gate.set_property("drop", False)
    return True


def set_visibility(fps):
    global hidden, timer
    if fps == 1:
        if not hidden:
            with gate_lock:
                hidden = True
                gate.set_property("drop", True)
            pulse()
            timer = GLib.timeout_add(1000, pulse)
        return
    if timer:
        GLib.source_remove(timer)
        timer = 0
    if limiter.get_property("max-rate") != fps:
        limiter.set_property("max-rate", fps)
    request_keyframe()
    with gate_lock:
        hidden = False
        gate.set_property("drop", False)


def update(*_):
    try:
        data = control.recv(5)
        if not data:
            loop.quit()
            return False
        if len(data) != 4:
            raise ValueError("invalid GStreamer capture command length")
        command, = struct.unpack("<I", data)
        if command & 0x80000000:
            set_visibility(command & 0x7fffffff)
        elif command:
            encoder.set_property("bitrate", command)
            if encoder.get_property("bitrate") != command:
                raise ValueError("x264enc rejected bitrate")
        else:
            request_keyframe()
        control.send(data)
        return True
    except Exception as exc:
        print(exc, file=sys.stderr)
        loop.quit()
        return False


def message(_, msg):
    if msg.type == Gst.MessageType.ERROR:
        print(msg.parse_error()[0], file=sys.stderr)
        loop.quit()
    elif msg.type == Gst.MessageType.EOS:
        loop.quit()


bus = pipeline.get_bus()
bus.add_signal_watch()
bus.connect("message", message)
GLib.io_add_watch(control.fileno(), GLib.PRIORITY_DEFAULT,
                  GLib.IO_IN | GLib.IO_HUP | GLib.IO_ERR, update)
try:
    if int(sys.argv[1]) == 1:
        set_visibility(1)
    if pipeline.set_state(Gst.State.PLAYING) == Gst.StateChangeReturn.FAILURE:
        sys.exit("failed to start GStreamer")
    loop.run()
finally:
    pipeline.set_state(Gst.State.NULL)
