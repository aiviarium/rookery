#!/usr/bin/env python3
"""The accessibility (AT-SPI) tree of the shared desktop, for `box desktop tree`.

  atspi-tree.py tree [--window ID]   the tree as JSON on stdout
  atspi-tree.py act PATH             run the element's first action

An element is {role, name, states, bounds: {x, y, w, h}, actions, path,
children}. Its path is the child-index path from the desktop root, such as
"0/3/1". The tree stops at depth 12 and 2000 elements and then says
`truncated: true`. `act` prints {"done": true} after the element's first
action, or {"done": false, "bounds": {...}} for an element without one.
"""
import json
import subprocess
import sys

import pyatspi

MAX_DEPTH = 12
MAX_NODES = 2000


def window_geometry(window_id):
    """The screen box of an X window, to pick the application windows in it."""
    out = subprocess.run(
        ["xdotool", "getwindowgeometry", "--shell", window_id],
        check=True, capture_output=True, text=True, timeout=10,
    ).stdout
    values = dict(line.split("=", 1) for line in out.split() if "=" in line)
    return tuple(int(values[k]) for k in ("X", "Y", "WIDTH", "HEIGHT"))


def bounds(node):
    try:
        e = node.queryComponent().getExtents(pyatspi.DESKTOP_COORDS)
        return {"x": e.x, "y": e.y, "w": e.width, "h": e.height}
    except Exception:
        return {"x": 0, "y": 0, "w": 0, "h": 0}


def actions(node):
    try:
        a = node.queryAction()
        return [a.getName(i) for i in range(a.nActions)]
    except Exception:
        return []


def states(node):
    try:
        names = [s.value_nick for s in node.getState().getStates()]
        return sorted(names)
    except Exception:
        return []


class Walk:
    def __init__(self):
        self.count = 0
        self.truncated = False

    def node(self, acc, path, depth):
        self.count += 1
        out = {
            "role": acc.getRoleName(),
            "name": acc.name or "",
            "states": states(acc),
            "bounds": bounds(acc),
            "actions": actions(acc),
            "path": "/".join(map(str, path)),
            "children": [],
        }
        if depth >= MAX_DEPTH:
            if acc.childCount:
                self.truncated = True
            return out
        for i in range(acc.childCount):
            if self.count >= MAX_NODES:
                self.truncated = True
                break
            try:
                child = acc.getChildAtIndex(i)
            except Exception:
                child = None
            if child is None:
                continue
            out["children"].append(self.node(child, path + [i], depth + 1))
        return out


def inside(window, box):
    b = bounds(window)
    x, y, w, h = box
    return abs(b["x"] - x) <= 40 and abs(b["y"] - y) <= 60 and abs(b["w"] - w) <= 40 and abs(b["h"] - h) <= 60


def tree(window_id):
    desktop = pyatspi.Registry.getDesktop(0)
    walk = Walk()
    root = walk.node(desktop, [], 0) if not window_id else None
    if window_id:
        box = window_geometry(window_id)
        root = {"role": "desktop", "name": "", "states": [], "bounds": bounds(desktop), "actions": [],
                "path": "", "children": []}
        for i, app in enumerate(desktop):
            for j in range(app.childCount):
                try:
                    win = app.getChildAtIndex(j)
                except Exception:
                    continue
                if win is not None and inside(win, box):
                    root["children"].append(walk.node(win, [i, j], 2))
    if walk.truncated:
        root["truncated"] = True
    return root


def element(path):
    acc = pyatspi.Registry.getDesktop(0)
    if path:
        for part in path.split("/"):
            acc = acc.getChildAtIndex(int(part))
            if acc is None:
                raise SystemExit("no element at path " + path)
    return acc


def act(path):
    acc = element(path)
    if actions(acc):
        acc.queryAction().doAction(0)
        return {"done": True}
    return {"done": False, "bounds": bounds(acc)}


def main(argv):
    if len(argv) >= 2 and argv[1] == "tree":
        window = None
        if len(argv) == 4 and argv[2] == "--window":
            window = argv[3]
        elif len(argv) != 2:
            raise SystemExit("usage: atspi-tree.py tree [--window ID]")
        print(json.dumps(tree(window)))
    elif len(argv) == 3 and argv[1] == "act":
        print(json.dumps(act(argv[2])))
    else:
        raise SystemExit("usage: atspi-tree.py tree [--window ID] | act PATH")


if __name__ == "__main__":
    main(sys.argv)
