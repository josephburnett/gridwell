"""The X server's own pointer, driven through XTest, one command per line on
stdin, each answered "ok" (or a value) on stdout. Playwright's input enters
the root page below where a native child view takes the mouse, so a spec that
must see what a real pointer does over a live url view drives this. It needs
only libX11 and libXtst, which Electron itself links.

  move X Y        warp the pointer to screen (X, Y)
  down B / up B   press or release button B (1 left, 2 middle, 3 right)
  wheel N         N wheel notches at the pointer, down when positive
  ctrl down / up  hold or let go of Control, as a pinch's wheel carries it
  pixel X Y       the screen's pixel at (X, Y) as "R G B", as the server
                  holds it, which is what the user sees
"""

import ctypes
import sys


x11 = ctypes.CDLL("libX11.so.6")
xtst = ctypes.CDLL("libXtst.so.6")
x11.XOpenDisplay.restype = ctypes.c_void_p
x11.XOpenDisplay.argtypes = [ctypes.c_char_p]
x11.XDefaultRootWindow.restype = ctypes.c_ulong
x11.XDefaultRootWindow.argtypes = [ctypes.c_void_p]
x11.XFlush.argtypes = [ctypes.c_void_p]
x11.XSync.argtypes = [ctypes.c_void_p, ctypes.c_int]
x11.XGetImage.restype = ctypes.c_void_p
x11.XGetImage.argtypes = [ctypes.c_void_p, ctypes.c_ulong, ctypes.c_int, ctypes.c_int,
                          ctypes.c_uint, ctypes.c_uint, ctypes.c_ulong, ctypes.c_int]
x11.XGetPixel.restype = ctypes.c_ulong
x11.XGetPixel.argtypes = [ctypes.c_void_p, ctypes.c_int, ctypes.c_int]
xtst.XTestFakeMotionEvent.argtypes = [ctypes.c_void_p, ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_ulong]
xtst.XTestFakeButtonEvent.argtypes = [ctypes.c_void_p, ctypes.c_uint, ctypes.c_int, ctypes.c_ulong]
xtst.XTestFakeKeyEvent.argtypes = [ctypes.c_void_p, ctypes.c_uint, ctypes.c_int, ctypes.c_ulong]
x11.XKeysymToKeycode.restype = ctypes.c_ubyte
x11.XKeysymToKeycode.argtypes = [ctypes.c_void_p, ctypes.c_ulong]
CONTROL_L = 0xFFE3

dpy = x11.XOpenDisplay(None)
if not dpy:
    print("no display", flush=True)
    sys.exit(1)
root = x11.XDefaultRootWindow(dpy)
ALL_PLANES = 0xFFFFFFFF
Z_PIXMAP = 2

for line in sys.stdin:
    f = line.split()
    if not f:
        continue
    out = "ok"
    if f[0] == "move":
        xtst.XTestFakeMotionEvent(dpy, -1, int(f[1]), int(f[2]), 0)
    elif f[0] in ("down", "up"):
        xtst.XTestFakeButtonEvent(dpy, int(f[1]), 1 if f[0] == "down" else 0, 0)
    elif f[0] == "wheel":
        n = int(f[1])
        for _ in range(abs(n)):
            b = 5 if n > 0 else 4
            xtst.XTestFakeButtonEvent(dpy, b, 1, 0)
            xtst.XTestFakeButtonEvent(dpy, b, 0, 0)
    elif f[0] == "ctrl":
        xtst.XTestFakeKeyEvent(dpy, x11.XKeysymToKeycode(dpy, CONTROL_L), 1 if f[1] == "down" else 0, 0)
    elif f[0] == "pixel":
        img = x11.XGetImage(dpy, root, int(f[1]), int(f[2]), 1, 1, ALL_PLANES, Z_PIXMAP)
        p = x11.XGetPixel(img, 0, 0) if img else 0
        out = "%d %d %d" % ((p >> 16) & 255, (p >> 8) & 255, p & 255)
    x11.XSync(dpy, 0)
    print(out, flush=True)
