"""Offline SSE traces. Never open a network connection."""
import json
import queue
import unittest

from events import Events


class Stream:
    headers = {"Content-Type": "text/event-stream; charset=utf-8"}

    def __init__(self):
        self.lines = queue.Queue()
        self.lines.put(b"event: ready\r\ndata: {\"protocol_version\":1,\r\ndata: \"requires_snapshot\":true}\r\n\r\n")

    def __iter__(self):
        for chunk in iter(self.lines.get, b""):
            yield from chunk.splitlines(keepends=True)

    def emit(self, key, kind, resource="session", rid="paper", user="owner", **data):
        body = json.dumps(dict(event_id=str(key), type=kind, user_id=user, resource_type=resource,
                               resource_id=rid, payload=data))
        self.lines.put(f": keepalive\n\nid: {key}\nevent: {kind}\ndata: {body}\n\n".encode())

    def close(self):
        self.lines.put(b"")


class ObserverTests(unittest.TestCase):
    def setUp(self):
        self.stream = Stream()
        self.events = Events(lambda path, timeout: self.stream, ["pai"], "owner")
        self.addCleanup(self.events.close)
        self.events.watch("paper", "pai")

    def test_scoped_events_and_interrupted_prefix(self):
        self.events.start()
        with self.assertRaises(ValueError):
            self.events.watch("outside", "other")
        self.stream.emit(11, "session.updated", rid="unwatched", bot_id="pai")
        self.stream.emit(2, "bot.memory.changed", "bot", "other")
        self.stream.emit(3, "message.created", "message", "msg", session_id="unwatched")
        self.stream.emit(4, "bot.memory.changed", "bot", "pai")
        self.stream.emit(5, "message.created", "message", "mem", session_id="paper", role="system",
                         memory_update={"added": 1, "text": "hidden"})
        self.stream.emit(8, "session.updated", bot_id="pai", status="running", unread_count=1,
                         runtime_activity={"running_workers": 1, "active_turn": True, "extra": "hidden"})
        scope = dict(session_id="paper", bot_id="pai", turn_id="turn")
        self.stream.emit(7, "chat.stream.start", **scope, seq=0)
        self.stream.emit(9, "chat.stream.delta", **scope, seq=1, delta="纸鸢", thinking_ms=140)
        self.stream.emit(9, "chat.stream.delta", **scope, seq=1, delta="纸鸢")
        self.stream.emit(10, "chat.stream.snapshot", **scope, seq=2, text="纸鸢站")
        self.stream.emit(11, "chat.stream.end", **scope, seq=3, status="canceled", message_id="cut")
        end = self.events.wait(lambda r: r.get("status") == "canceled", 1)
        self.assertEqual(end["message_id"], "cut")
        rows = self.events.snapshot()
        self.assertEqual([r["type"] for r in rows], [
            "bot.memory.changed", "message.created", "session.updated",
            "chat.stream.start", "chat.stream.delta", "chat.stream.snapshot", "chat.stream.end"])
        self.assertEqual((rows[1]["added"], rows[2]["unread_count"], rows[4]["chars"]), (1, 1, 2))
        self.assertEqual((rows[2]["running_workers"], rows[2]["active_turn"]), (1, True))
        self.assertEqual(rows[4]["thinking_ms"], 140)
        self.assertEqual(rows[5]["chars"], 3)
        self.assertNotIn("纸鸢", str(rows))
        self.assertNotIn("hidden", str(rows))
        self.assertIsNone(self.events.wait(lambda r: True, 0, since=len(rows)))

    def test_card_and_notice_are_distinct_and_deduplicated(self):
        self.events.start()
        self.stream.emit(1, "question.updated", task_id="task", activity_id="card",
                         decision_id="card", decision_status="pending", revision=1)
        notice = dict(session_id="paper", bot_id="pai", title="hidden", body="hidden", needs_you=True)
        for key in (2, 3):
            self.stream.emit(key, "notice.ready", notice_id="a" * 32, **notice)
        self.stream.emit(4, "notice.closed", notice_id="a" * 32)
        self.assertIsNotNone(self.events.wait(lambda r: r["type"] == "notice.closed", 1))
        card, ready, closed = self.events.snapshot()
        self.assertEqual((card["activity_id"], card["revision"]), ("card", 1))
        self.assertEqual(ready["notice_id"], closed["notice_id"])
        self.assertTrue(ready["needs_you"])
        self.assertNotIn("hidden", str(ready))

    def test_start_failure_does_not_echo_server_errors(self):
        def unavailable(path, timeout):
            raise OSError("hidden")
        with self.assertRaisesRegex(ConnectionError, "^sse_start_failed$"):
            Events(unavailable, ["pai"], "owner").start()

    def test_non_sse_response_cannot_claim_ready(self):
        self.stream.headers = {"Content-Type": "text/html"}
        with self.assertRaisesRegex(ConnectionError, "^sse_start_failed$"):
            self.events.start()

    def test_disconnect_is_not_silence(self):
        self.events.start()
        self.stream.emit(1, "collaboration.updated", "collaboration", "handoff",
                         session_id="paper", expect_reply=True)
        self.stream.close()
        with self.assertRaisesRegex(ConnectionError, "^sse_disconnected$"):
            self.events.wait(lambda r: False, 1)
        with self.assertRaises(ConnectionError):
            self.events.snapshot()
        self.assertTrue(self.events.partial()[0]["expect_reply"])

    def test_cross_account_stops_the_reader(self):
        self.events.start()
        self.stream.emit(1, "session.updated", user="other", bot_id="pai")
        with self.assertRaisesRegex(PermissionError, "^sse_account_mismatch$"):
            self.events.wait(lambda r: True, 1)
        self.assertEqual(self.events.partial(), [])

    def test_misrouted_notice_cannot_prove_silence(self):
        self.events.start()
        self.stream.emit(1, "notice.ready", rid="other", session_id="paper", bot_id="pai",
                         notice_id="b" * 32, title="hidden", body="hidden", needs_you=False)
        with self.assertRaisesRegex(ConnectionError, "^sse_invalid_frame$"):
            self.events.wait(lambda r: True, 1)
        self.assertEqual(self.events.partial(), [])

    def test_invalid_frame_is_not_a_notice(self):
        self.events.start()
        self.stream.emit(1, "notice.ready", session_id="paper", bot_id="pai",
                         notice_id="bad", title="hidden", body="hidden", needs_you=False)
        with self.assertRaisesRegex(ConnectionError, "^sse_invalid_frame$"):
            self.events.wait(lambda r: True, 1)
        self.assertEqual(self.events.partial(), [])


if __name__ == "__main__":
    unittest.main()
