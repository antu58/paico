import { nodeDisplayName } from "./nodeNames";
import { type Bot, type Workspace, type Node, type ExecutionRoute } from "./models";
export const isExecutionNode = (n:Node) => !n.ephemeral && n.supports_agents!==false && !["browser","ios","android"].includes(n.device_type||"server");
export const memberSummary = (role?:string,persona?:string) => ({secretary:"协助安排个人事务、协调派派之间的协作",product:"梳理产品目标与需求，规划功能及验收标准",design:"负责体验与视觉设计，完善交互及可用性",developer:"负责技术方案、功能开发与代码质量",qa:"制定测试计划，验证功能质量与交付结果",ops:"负责部署、运行维护与服务稳定性",growth:"分析增长机会，推动实验并复盘效果"} as Record<string,string>)[role||""] || persona?.trim().split(/[。\n！？]/).filter(Boolean)[0]?.slice(0,45) || "协助推进任务并跟踪交付结果";
export const executionIntent=(text:string)=>/帮我执行|执行任务|开始工作|帮我开发|帮我实现|帮我编写|运行任务|继续开发|execute the task|run the task|implement the/i.test(text);
export function previewRoute(state:Workspace,bot:Bot,explicit?:string,explicitEngine?:string):ExecutionRoute{
 const nodes=state.nodes.filter(isExecutionNode);
 const available=(node:Node)=>node.agents.filter(a=>a.enabled && a.ready!==false && a.runnable!==false);
 const defaultKind=(node:Node)=>{
   if(node.default_worker_engine)return node.default_worker_engine;
   const ready=available(node);
   return !node.worker_selection_required && ready.length===1 ? ready[0].kind : "";
 };
 const options=nodes.filter(n=>n.accepting_work!==false && n.online).flatMap(node=>{
   const engine=defaultKind(node);
   return available(node).some(agent=>agent.kind===engine) ? [{id:node.node_id,name:nodeDisplayName(node),online:true,engines:[engine]}] : [];
 });
 const selected=explicit?nodes.find(n=>n.node_id===explicit):nodes.length===1?nodes[0]:nodes.find(n=>n.node_id===bot.last_node_id);
 if(!selected)return{status:"select_node",message:"请选择本次设备。",options};
 const result={node_id:selected.node_id,node_name:nodeDisplayName(selected)};
 const target=explicitEngine || defaultKind(selected);
 if(selected.accepting_work===false)return{...result,status:"device_paused",message:"设备已暂停使用，请主人在设备详情的更多菜单中允许使用。",options};
 if(!selected.online)return{...result,status:"node_offline",engine:target,message:"设备离线",options};
 const agent=available(selected).find(a=>a.kind===target);
 if(!agent)return{...result,status:"agent_unavailable",engine:target,message:"请检查设备的默认智能体配置。",options};
 return{...result,status:"ready",engine:agent.kind,model:agent.model||undefined,thinking:agent.thinking||undefined,message:"已锁定设备 "+nodeDisplayName(selected)+"。请确认提交本次任务。"};
}
