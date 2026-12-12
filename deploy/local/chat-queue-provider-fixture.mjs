// A deterministic OpenAI-compatible streaming provider for the isolated queue
// acceptance. Long responses remain open until canceled; no paid model API.
import http from "node:http";

http.createServer(async (req, res) => {
  if (req.method !== "POST" || req.url !== "/v1/chat/completions") {
    res.writeHead(404).end(); return;
  }
  const buffers = [];
  for await (const part of req) buffers.push(part);
  const body = JSON.parse(Buffer.concat(buffers));
  const messages = body.messages || [];
  const content = value => typeof value === "string" ? value : (value || []).map(p => p.text || "").join("");
  const prompt = content([...messages].reverse().find(m => m.role === "user")?.content);
  const last = messages.at(-1);
  res.writeHead(200, {"Content-Type": "text/event-stream", "Cache-Control": "no-cache"});
  const send = (delta, finish_reason = null) => res.write("data: " + JSON.stringify({
    id: "chatcmpl-queue-fixture", object: "chat.completion.chunk",
    created: Math.floor(Date.now() / 1000), model: body.model,
    choices: [{index: 0, delta, finish_reason}]
  }) + "\n\n");
  const finish = text => { if (text) send({content: text}); send({}, "stop"); res.end("data: [DONE]\n\n"); };
  send({role: "assistant"});
  if (last?.role === "tool") {
    finish("Background task dispatched.");
  } else if (prompt.includes("SKIFF_QUEUE_TEST_DISPATCH")) {
    const match = body.tools?.find(t => ["device_tasks", "mcp__skiff__device_tasks"].includes(t.function?.name));
    if (!match) { finish("Dispatch tool missing."); return; }
    send({tool_calls: [{index: 0, id: "queue_background_dispatch", type: "function", function: {
      name: match.function.name, arguments: JSON.stringify({action: "dispatch", task: "SKIFF_QUEUE_BACKGROUND_TASK", node_id: "queue-test-device", engine: "pi"})
    }}]});
    send({}, "tool_calls"); res.end("data: [DONE]\n\n");
  } else if (prompt.includes("SKIFF_QUEUE_LONG_ALPHA") || prompt.includes("SKIFF_QUEUE_LONG_BRAVO")) {
    const word = prompt.includes("SKIFF_QUEUE_LONG_ALPHA") ? "Alpha" : "Bravo";
    send({content: "**" + word + " partial reply** "});
    const timer = setTimeout(() => finish(" completed."), 120_000);
    res.on("close", () => clearTimeout(timer));
  } else {
    finish("Short reply completed.");
  }
}).listen(19892, "127.0.0.1", () => console.log("READY " + process.pid));
