"""Read-only SSE observer. A broken connection cannot prove silence."""
import json
import re
import socket
import threading
import time

# Whitelist only the metadata needed for assertions. Never keep an envelope or body.
FIELDS = {
    "session.updated": "operation status unread_count needs_you revision turn_revision active_turn_id",
    "question.updated": "task_id activity_id decision_id decision_status revision status",
    "message.created": "operation role",
    "collaboration.updated": "operation expect_reply",
    "notice.ready": "notice_id needs_you",
    "notice.closed": "notice_id",
    "chat.stream.start": "turn_id seq",
    "chat.stream.delta": "turn_id seq",
    "chat.stream.snapshot": "turn_id seq",
    "chat.stream.end": "turn_id seq message_id status",
}


def _frames(stream):
    kind, data = "", []
    for raw in stream:
        line = raw.rstrip(b"\r\n")
        if line.startswith(b"event:"):
            kind = line[6:].strip().decode()
        elif line.startswith(b"data:"):
            data.append(line[5:])
        elif not line:
            if data:
                yield kind, json.loads(b"\n".join(data))
            kind, data = "", []


class Events:
    """Use one connection per observation window. Reconnect only between windows."""

    def __init__(self, open_stream, bot_ids, user_id):
        self._open, self._bots, self._user = open_stream, frozenset(bot_ids), user_id
        self._topics, self._rows = {}, []
        self._cv = threading.Condition()
        self._stream = self._thread = None
        self._error = "sse_start_failed"

    def watch(self, session_id, bot_id):
        with self._cv:
            if not session_id or bot_id not in self._bots or self._topics.setdefault(session_id, bot_id) != bot_id:
                raise ValueError("unowned_session")

    def start(self):
        if self._stream is not None:
            raise RuntimeError("sse_already_started")
        try:
            self._stream = self._open("/notifications/stream", 40)
            if self._stream.headers["Content-Type"].split(";")[0] != "text/event-stream":
                raise ValueError
            frames = _frames(self._stream)
            kind, data = next(frames)
            if kind != "ready" or data.get("protocol_version") != 1 or data.get("requires_snapshot") is not True:
                raise ValueError
            self._error = None
            self._thread = threading.Thread(target=self._read, args=(frames,), daemon=True)
            self._thread.start()
            return self
        except Exception:
            self._error = "sse_start_failed"
            self.close()
            raise ConnectionError("sse_start_failed") from None

    def _project(self, event):
        kind, rid = event["type"], event["resource_id"]
        if kind == "bot.memory.changed" and rid in self._bots and event["resource_type"] == "bot":
            return dict(type=kind, resource_id=rid, bot_id=rid, session_id=None)
        if kind not in FIELDS:
            return
        p = event["payload"]
        target = {"message.created": "message", "collaboration.updated": "collaboration"}.get(kind, "session")
        sid = rid if target == "session" else p.get("session_id")
        bot = self._topics.get(sid)
        if not bot and p.get("session_id") not in self._topics:
            return
        if (not bot or event["resource_type"] != target or p.get("bot_id", bot) != bot
                or p.get("session_id", sid) != sid):
            raise ValueError
        row = dict(type=kind, resource_id=rid, bot_id=bot, session_id=sid)
        row.update({k: p[k] for k in FIELDS[kind].split() if p.get(k) is not None})
        if kind == "session.updated":
            activity = p.get("runtime_activity", {})
            fields = ("running", "active_turn", "running_workers", "active_collaborations",
                      "pending_receipts", "queued_messages")
            row.update({k: activity[k] for k in fields if type(activity.get(k)) in (bool, int)})
        if kind.startswith("chat.stream.") or kind == "notice.ready":
            if not p["bot_id"] or not p["session_id"]:
                raise ValueError
        if kind == "notice.ready":
            if not (re.fullmatch("[a-f0-9]{32}", p["notice_id"]) and p["title"].strip() and p["body"].strip()
                    and type(p["needs_you"]) is bool):
                raise ValueError
            row["chars"] = len(p["body"])
        if kind.startswith("chat.stream."):
            if not p["turn_id"] or type(p["seq"]) is not int or p["seq"] < 0:
                raise ValueError
            row.update({k: p[k] for k in ("turn_revision", "waiting_ms", "thinking_ms") if type(p.get(k)) is int})
            text = {"chat.stream.delta": "delta", "chat.stream.snapshot": "text"}.get(kind)
            row["chars"] = len(p[text].strip()) if text else 0
        if kind == "message.created" and p.get("memory_update"):
            row.update({k: v for k, v in p["memory_update"].items()
                        if k in ("added", "edited", "removed") and type(v) is int})
        if not all(type(v) in (int, bool) or isinstance(v, str) and re.fullmatch(r"[a-zA-Z0-9_-]{1,128}", v)
                   for k, v in row.items() if k != "type"):
            raise ValueError
        return row

    def _read(self, frames):
        seen = set()
        error = "sse_disconnected"
        try:
            for kind, event in frames:
                if event["user_id"] != self._user:
                    error = "sse_account_mismatch"
                    break
                if kind != event["type"] or not event["event_id"].isdigit():
                    raise ValueError
                with self._cv:
                    row = self._project(event)
                    if not row:
                        continue
                    key = ((kind, row["session_id"], row["notice_id"]) if kind.startswith("notice.")
                           else event["event_id"])
                    if key not in seen:
                        seen.add(key)
                        self._rows.append(dict(row, at=time.monotonic()))
                        self._cv.notify_all()
        except (ValueError, TypeError, KeyError, AttributeError):
            error = "sse_invalid_frame"
        except Exception:
            pass  # Never expose a raw frame or a transport exception in a thread traceback.
        finally:
            with self._cv:
                self._error = error
                self._cv.notify_all()

    def _check(self):
        if self._error == "sse_account_mismatch":
            raise PermissionError(self._error)
        if self._error:
            raise ConnectionError(self._error)

    def wait(self, predicate, timeout=10, since=0):
        deadline = time.monotonic() + timeout
        with self._cv:
            while True:
                self._check()
                for row in self._rows[since:]:
                    if predicate(row):
                        return row.copy()
                since = len(self._rows)
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    return None
                self._cv.wait(remaining)

    def snapshot(self):
        with self._cv:
            self._check()
            return self.partial()

    def partial(self):
        """Positive evidence only. This unchecked trace may be incomplete."""
        with self._cv:
            return [row.copy() for row in self._rows]

    def close(self):
        if self._stream is not None:
            # Unblock urllib's reader before closing its buffered file.
            try:
                self._stream.fp.raw._sock.shutdown(socket.SHUT_RDWR)
            except (AttributeError, OSError):
                pass
            self._stream.close()
            if self._thread and self._thread.is_alive():
                self._thread.join()
