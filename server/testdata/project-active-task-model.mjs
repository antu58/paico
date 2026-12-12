// The model fixture chooses the destination from the running server's tool
// result. The test gives it no worker, session, or recipient identifiers.
export function projectTaskResponse({prompt, last, body, messages, content}) {
  const external = prompt.endsWith("RPC forward the glossary correction");
  const delegate = prompt === "RPC ask the glossary editor for a review";
  const forwarded = prompt.endsWith("Include the terminology correction in the glossary.");
  const delegated = prompt.endsWith("Check the examples in the glossary.");
  if (!(external || delegate || forwarded || delegated)) return;

  const say = content => [{content}, "stop"];
  const tool = (name, args) => {
    const fn = body.tools?.find(t => t.function.name === "mcp__skiff__" + name)?.function;
    if (!fn) return say("Missing tool " + name);
    return [{tool_calls: [{index: 0, id: "glossary_" + name, type: "function",
      function: {name: fn.name, arguments: JSON.stringify(args)}}]}, "tool_calls"];
  };
  // MCP responses include their actual server HTTP status and JSON payload.
  let result;
  if (last.role === "tool") {
    const response = content(last.content).match(/^HTTP 2\d\d: (.*)$/s);
    if (!response) return say("Tool failed: " + content(last.content));
    result = JSON.parse(response[1]);
  }
  if (external || delegate) {
    if (!result) {
      if (external && (!prompt.includes("Glossary review") || !prompt.includes('"session_id"')))
        return say("External turn is missing the project task context");
      return tool("project_tasks", {action:"list", project_code: "P-001"});
    }
    if (result.tasks) {
      const card = result.tasks.find(task => task.title === "Glossary review");
      if (!card?.session_id || !card.id || !card.bot_id) return say("Missing active task card");
      return external
        ? tool("collaborations", {action:"forward", target_task_id: card.id, project_code: card.project_code,
          message: "Include the terminology correction in the glossary."})
        : tool("collaborations", {action:"send", to_bot_id: card.bot_id, target_task_id: card.id, project_code: card.project_code,
          kind: "ask", title: "Glossary examples", body: "Check the examples in the glossary."});
    }
    if ((external && result.message_id && result.status === "queued") || (delegate && result.collaboration?.id))
      return say("已同步至 P-001 的术语表任务会话。");
    return say("Missing delivery acknowledgement");
  }
  if (!messages.some(m => m.role === "user" && content(m.content).includes("Original glossary evidence")))
    return say("Missing original task conversation history");
  if (!result) return tool("project_tasks", {action:"list", project_code:"P-001"});
  if (!result.tasks?.some(w => w.title==="Glossary review" && w.status==="doing" && w.activities.some(a=>a.activity_type==="device_run" && a.status==="succeeded")))
    return say("Original device task missing");
  return say(forwarded ? "已把术语更正加入本轮校对。" : "已核对术语表例句。");
}
