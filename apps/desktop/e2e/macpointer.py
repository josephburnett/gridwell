"""The macOS pointer, posted through Quartz event services (CGEventPost at the
HID tap), one command per line on stdin, each answered "ok" (or a value) on
stdout: xpointer.py's protocol, so xpointer.ts drives either. The window
server routes the event to the view under it as it routes a mouse's. Posting
needs the Accessibility (PostEvent) grant, which GitHub's macOS runners give
the runner's shell; reading a pixel needs Screen Recording.

  move X Y        move the pointer to global (X, Y), in points
  down B / up B   press or release button B (1 left, 2 middle, 3 right)
  pixel X Y       not supported here: answers "unsupported"
"""

import ctypes
import ctypes.util
import sys
import time

cg = ctypes.CDLL(ctypes.util.find_library("CoreGraphics") or
                 "/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
cf = ctypes.CDLL(ctypes.util.find_library("CoreFoundation") or
                 "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")


class CGPoint(ctypes.Structure):
    _fields_ = [("x", ctypes.c_double), ("y", ctypes.c_double)]


cg.CGEventCreateMouseEvent.restype = ctypes.c_void_p
cg.CGEventCreateMouseEvent.argtypes = [ctypes.c_void_p, ctypes.c_uint32, CGPoint, ctypes.c_uint32]
cg.CGEventPost.argtypes = [ctypes.c_uint32, ctypes.c_void_p]
cg.CGEventSetIntegerValueField.argtypes = [ctypes.c_void_p, ctypes.c_uint32, ctypes.c_int64]
cf.CFRelease.argtypes = [ctypes.c_void_p]

HID_TAP = 0
CLICK_STATE = 1  # kCGMouseEventClickState
# Per button (1 left, 2 middle, 3 right): the CGMouseButton, and the event
# types of its down, up and a move while it is held.
BUTTONS = {1: (0, 1, 2, 6), 2: (2, 25, 26, 27), 3: (1, 3, 4, 7)}
MOVED = 5

held = []
at = CGPoint(0, 0)


def post(kind, button):
    ev = cg.CGEventCreateMouseEvent(None, kind, at, button)
    if kind in (1, 2, 3, 4, 25, 26):
        cg.CGEventSetIntegerValueField(ev, CLICK_STATE, 1)
    cg.CGEventPost(HID_TAP, ev)
    cf.CFRelease(ev)


for line in sys.stdin:
    f = line.split()
    if not f:
        continue
    out = "ok"
    if f[0] == "move":
        at = CGPoint(float(f[1]), float(f[2]))
        if held:
            b = BUTTONS[held[-1]]
            post(b[3], b[0])
        else:
            post(MOVED, 0)
    elif f[0] == "down":
        n = int(f[1])
        held.append(n)
        post(BUTTONS[n][1], BUTTONS[n][0])
    elif f[0] == "up":
        n = int(f[1])
        if n in held:
            held.remove(n)
        post(BUTTONS[n][2], BUTTONS[n][0])
    elif f[0] == "pixel":
        out = "unsupported"
    # The window server delivers asynchronously; a beat lets it land before
    # the spec reads what it did, as XSync does for xpointer.py.
    time.sleep(0.01)
    print(out, flush=True)
