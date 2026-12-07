# rookery_events: one JSON line per ended task, for rookeryd, on the file
# descriptor in ROOKERY_EVENTS_FD (or the file ROOKERY_EVENTS_FILE).
# rookeryd turns them into the TaskEvents of rookery.host@1 Apply.apply;
# the default callback's output stays the apply's log.
#
# A line is {"play": str, "task": str, "status": "ok|changed|failed|skipped",
# "ms": int}, with "feature": str for a feature's tasks and "message": str
# for a failed task, and the last one {"end": true, "ok": bool, "changed": int,
# "failed": int, "skipped": int}.
from __future__ import annotations

import json
import os
import time

from ansible.plugins.callback import CallbackBase

DOCUMENTATION = """
name: rookery_events
type: notification
short_description: task events for rookeryd
description: Writes one JSON line per ended task for rookeryd.
"""


class CallbackModule(CallbackBase):
    CALLBACK_VERSION = 2.0
    CALLBACK_TYPE = "notification"
    CALLBACK_NAME = "rookery_events"
    CALLBACK_NEEDS_ENABLED = True

    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self._out = None
        fd = os.environ.get("ROOKERY_EVENTS_FD")
        path = os.environ.get("ROOKERY_EVENTS_FILE")
        if fd:
            self._out = os.fdopen(int(fd), "w", buffering=1)
        elif path:
            self._out = open(path, "a", buffering=1)
        self._play = ""
        self._feature = ""
        self._started = {}
        self._counts = {"changed": 0, "failed": 0, "skipped": 0}

    def _emit(self, obj):
        if self._out is not None:
            self._out.write(json.dumps(obj, separators=(",", ":")) + "\n")

    def v2_playbook_on_play_start(self, play):
        self._play = play.get_name().strip()

    def v2_playbook_on_task_start(self, task, is_conditional):
        self._started[task._uuid] = time.monotonic()

    def _task(self, result, status, message=""):
        task = result._task
        start = self._started.get(task._uuid, time.monotonic())
        name = task.get_name().strip()
        # A role's tasks are named "role : task"; the events name the task.
        if getattr(task, "_role", None) is not None and " : " in name:
            name = name.split(" : ", 1)[1]
        # The file that loops over the features marks where each one starts
        # and where the host's own tasks start again. The marker itself is
        # not a task event; it names the feature the lines after it belong
        # to, "" for the host's own.
        if name == "rookery_feature_start":
            self._feature = result._result.get("msg", "")
            return
        if status in self._counts:
            self._counts[status] += 1
        line = {"play": self._play, "task": name, "status": status,
                "ms": int((time.monotonic() - start) * 1000)}
        if self._feature:
            line["feature"] = self._feature
        if message:
            line["message"] = message
        self._emit(line)

    @staticmethod
    def _why(result):
        # What a failed task says: its error output, else its message, cut
        # to a line a job's log can show.
        r = result._result
        why = (r.get("stderr") or r.get("msg") or "").strip()
        why = " ".join(why.split())
        return why[:400]

    def v2_runner_on_ok(self, result):
        self._task(result, "changed" if result._result.get("changed") else "ok")

    def v2_runner_on_failed(self, result, ignore_errors=False):
        if ignore_errors:
            self._task(result, "ok")
        else:
            self._task(result, "failed", self._why(result))

    def v2_runner_on_skipped(self, result):
        self._task(result, "skipped")

    def v2_runner_on_unreachable(self, result):
        self._task(result, "failed", self._why(result))

    def v2_playbook_on_stats(self, stats):
        s = stats.summarize("localhost")
        failed = s.get("failures", 0) + s.get("unreachable", 0)
        # A task a block's rescue took care of is a failed task event but
        # no failure of the apply, so the end counts what Ansible does.
        end = {"end": True, "ok": failed == 0, "changed": self._counts["changed"],
               "failed": failed, "skipped": self._counts["skipped"]}
        self._emit(end)
