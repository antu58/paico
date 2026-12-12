import { nodeDisplayName } from "./nodeNames";
import { needsAttention } from "./attention";
import { type ProjectInput, type Bot, type QuestionCard, type Workspace, type Node, type Session, type ExecutionRoute, type GroupInput, now, uid } from "./models";
export const isExecutionNode = (n:Node) => !n.ephemeral && n.supports_agents!==false && !["browser","ios","android"].includes(n.device_type||"server");
export const memberSummary = (role?:string,persona?:string) => ({secretary:"协助安排个人事务、创建项目并协调派派之间的协作",project_manager:"负责项目目标、计划、进度与派派协作",group_manager:"统筹组内项目，协调目标、进度与跨项目协作",product:"梳理产品目标与需求，规划功能及验收标准",design:"负责体验与视觉设计，完善交互及可用性",developer:"负责技术方案、功能开发与代码质量",qa:"制定测试计划，验证功能质量与交付结果",ops:"负责部署、运行维护与服务稳定性",growth:"分析增长机会，推动实验并复盘效果"} as Record<string,string>)[role||""] || persona?.trim().split(/[。\n！？]/).filter(Boolean)[0]?.slice(0,45) || "协助推进项目任务并跟踪交付结果";
export const executionIntent=(text:string)=>/帮我执行|执行任务|开始工作|帮我开发|帮我实现|帮我编写|运行任务|继续开发|execute the task|run the task|implement the/i.test(text);
export function previewRoute(state:Workspace,bot:Bot,explicit?:string,_explicitEngine?:string):ExecutionRoute{
 const nodes=state.nodes.filter(isExecutionNode).sort((a,b)=>Number(b.type==="cloud")-Number(a.type==="cloud"));
 const defaultKind=(n:Node)=>{const ready=n.agents.filter(a=>a.enabled&&a.ready!==false&&a.runnable!==false);return ready.find(a=>a.kind===n.default_worker_engine)?.kind||(ready.length===1?ready[0].kind:n.default_worker_engine||"");};
 const options=nodes.filter(n=>n.online&&n.agents.some(a=>a.kind===defaultKind(n)&&a.enabled&&a.ready!==false&&a.runnable!==false)).map(n=>({id:n.node_id,name:nodeDisplayName(n),online:true,recommended:n.type==="cloud",engines:[defaultKind(n)]}));
 const selected=explicit?nodes.find(n=>n.node_id===explicit):nodes.length===1?nodes[0]:nodes.find(n=>n.node_id===bot.last_node_id);
 if(!selected)return{status:"select_node",message:"请选择本次设备。",options};
 const result={node_id:selected.node_id,node_name:nodeDisplayName(selected)};
 const target=defaultKind(selected);
 if(!selected.online)return{...result,status:"node_offline",engine:target,message:"设备离线",options};
 const agent=selected.agents.find(a=>a.kind===target&&a.enabled&&a.ready!==false&&a.runnable!==false);
 if(!agent)return{...result,status:"agent_unavailable",engine:target,message:"请检查设备的默认智能体配置。",options};
 return{...result,status:"ready",engine:agent.kind,model:agent.model||undefined,thinking:agent.thinking||undefined,message:"已锁定设备 "+nodeDisplayName(selected)+"。请确认提交本次任务。"};
}
export function previewCreateProject(state:Workspace,data:ProjectInput):Workspace {
 const name=data.name.trim(); if(!name)throw Error("请填写项目名称");
 const project_id=uid("project"),n=state.project_code_next||state.projects.length+1,code="P-"+String(n).padStart(3,"0");
 const bot_ids=[...new Set([...(data.bot_ids||[]),...(data.member_relations||[]).map(m=>m.bot_id)])];
 const members=bot_ids.map(bot_id=>({bot_id,relation_description:data.member_relations?.find(m=>m.bot_id===bot_id)?.relation_description||""}));
 return {...state,project_code_next:n+1,projects:[...state.projects,{...data,name,code,project_id,bot_ids,members,node_ids:[],created_at:now()}],groups:state.groups.map(g=>g.group_id===data.group_id?{...g,project_ids:[...g.project_ids,project_id]}:g),created_id:project_id};
}
export function groupCard(state:Workspace,message="",selected:string[]=[]):QuestionCard{
 const projects=state.projects.filter(p=>!p.group_id);
 return {kind:"group-bootstrap",title:"确认创建项目组",name:"项目组",description:message,fields:[{id:"project_ids",label:"选择要合并的项目（可留空）",mode:"multiple",options:projects.map(p=>({id:p.project_id,label:p.name})),default:[...new Set([...selected,...projects.filter(p=>message.toLowerCase().includes(p.name.toLowerCase())).map(p=>p.project_id)])],custom_input:true}]};
}
export function previewGroup(state:Workspace,data:GroupInput,existing?:Session):Workspace{
 const projects=state.projects.filter(p=>data.project_ids.includes(p.project_id)&&!p.group_id);
 if(projects.length!==new Set(data.project_ids).size)throw Error("请选择独立项目");
 const name=data.name.trim()||(projects.length?projects.map(p=>p.name).join(" · ").slice(0,30).replace(/项目$/,"")+"项目组":"");if(!name)throw Error("请填写项目组名称");
 const group_id=uid("group"),n=state.group_code_next||state.groups.length+1,code="PG-"+String(n).padStart(3,"0");
 const description=data.description.trim()||projects.map(p=>p.description?p.name+"："+p.description:p.name).join("；");
 const next={...state,group_code_next:n+1,groups:[...state.groups,{...data,name,description,group_id,code,direct_bot_ids:[...new Set([...(data.bot_ids||[]),...(data.member_relations||[]).map(m=>m.bot_id)])],members:data.member_relations||[],created_at:now(),updated_at:now()}],projects:state.projects.map(p=>data.project_ids.includes(p.project_id)?{...p,group_id}:p),created_id:group_id};
 if(!existing)return next;
 const pending = existing.messages.slice().reverse().find(m => !m.card_status && m.question_card?.kind === "group-bootstrap");
 const content="已创建项目组："+code+" "+name,ts=now();
 return {...next,created_session_id:existing.session_id,sessions:state.sessions.map(s=>s.session_id===existing.session_id?{...s,needs_you:needsAttention(s.messages.filter(m => m !== pending), state.items),updated_at:ts,last_message_at:ts,last_message_preview:content,messages:[...s.messages.map(m=>m===pending?{...m,card_status:"confirmed" as const}:m),{message_id:uid("msg"),role:"assistant" as const,content,created_at:ts,created_group_id:group_id}]}:s)};
}
