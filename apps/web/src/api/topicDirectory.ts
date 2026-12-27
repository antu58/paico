import {useEffect,useLayoutEffect,useMemo,useReducer,useRef} from "react";
import type {Session,TopicSplit,Workspace} from "./models";
import type {TopicActions,TopicClient,TopicStatus} from "./topics";

export type ReadingPositions=Map<string,{top:number;row?:string;offset?:number}>;

export function mainSession(rows:Session[],bot:string) {
  const main=rows.filter(s=>s.bot_id===bot && s.is_main===true && !s.deleting_at && !s.closed_at &&
    !s.connector_kind && !s.connector_id && !s.external_chat_id);
  return main.length===1 ? main[0] : undefined;
}

// Only the topics endpoint owns membership and order. Workspace deltas still
// own transcripts, runtime and read state, including during list refreshes.
export function useTopicDirectory(client:TopicClient|undefined,state:Workspace|null,epoch:{current:number},
  location:string,bot:string|undefined,selected:string|null,navigate:(id:string,bot:string,proposal?:string)=>void) {
  const [,render]=useReducer(n=>n+1,0);
  const owner=state?.account?.user_id;
  const view=useRef({location,sequence:0,bot,selected,navigate,state});
  if(view.current.location!==location)view.current.sequence++;
  Object.assign(view.current,{location,bot,selected,navigate,state});
  const directory=useMemo(()=>{
    const generation=epoch.current;
    const current=()=>!!owner && generation===epoch.current && view.current.state?.account?.user_id===owner && !disposed;
    let disposed=false,running=0,version=0;
    const rows=new Map<string,Session>(),recent=new Map<string,string[]>(),mains=new Map<string,string>();
    const tabs=new Map<string,{open:string[];history:string[];closedBeforeLoad?:Set<string>}>();
    const positions:ReadingPositions=new Map();
    const checkSelected=new Set<string>();
    const resolutions=new Map<string,TopicSplit>(),busy=new Set<string>();
    const visible=new Map<string,number>(),waiting=new Set<string>(),loading=new Set<string>();
    const failures=new Set<string>(),revisions=new Map<string,number>();
    const timers=new Map<string,ReturnType<typeof setTimeout>>();
    const revision=(id:string)=>revisions.get(id)??0;
    const check=(id:string,rev=revision(id))=>{
      if(!current() || rev!==revision(id) || !view.current.state?.bots.some(b=>b.bot_id===id&&!b.deleting_at))
        throw Error("Stale topic");
    };
    const remember=(s:Session)=>rows.set(s.session_id,s);
    const find=(id:string)=>rows.get(id)??view.current.state?.sessions.find(s=>s.session_id===id);
    async function read(id:string,status:TopicStatus,limit:number,offset:number) {
      check(id);
      const rev=revision(id);
      const page=await client!.list(id,status,limit,offset);
      check(id,rev);
      mains.set(id,page.main_session.session_id);
      remember(page.main_session);
      page.items.forEach(remember);
      return page;
    }
    // Resolve a historic link by ID. Never infer "active" from run status,
    // a matching title, or absence from the first four.
    const missing=new Error("Topic unavailable");
    async function resolve(id:string,target:string) {
      for(const status of ["active","archived"] as const) {
        const seen=new Set<string>();
        for(let offset=0;;){
          const page=await read(id,status,100,offset);
          const item=page.items.find(s=>s.session_id===target);
          if(item)return item;
          if(!page.has_more)break;
          const count=seen.size;
          page.items.forEach(s=>seen.add(s.session_id));
          if(count===seen.size)throw Error("Invalid topic page");
          offset+=page.items.length;
        }
      }
      throw missing;
    }
    function drain(){
      if(!current()||!client)return;
      for(const id of waiting){
        if(running>=3)break;
        if(loading.has(id))continue;
        waiting.delete(id);
        if(!visible.has(id) && id!==view.current.bot)continue;
        loading.add(id);running++;
        const rev=revision(id);
        void read(id,"active",4,0).then(async page=>{
          recent.set(id,page.items.map(s=>s.session_id));
          failures.delete(id);
          const target=view.current.selected;
          if(target && view.current.bot===id && checkSelected.delete(target) && find(target)?.is_main===false &&
            !find(target)?.connector_kind && !recent.get(id)?.includes(target)){
            const seq=view.current.sequence,previous=find(target)?.topic_status;
            const item=await resolve(id,target).catch(error=>{
              if(error!==missing)throw error;
              rows.delete(target);
              return undefined;
            });
            check(id,rev);
            if(seq===view.current.sequence && target===view.current.selected &&
               (!item || (previous==="active" && item.topic_status==="archived")))
              view.current.navigate(page.main_session.session_id,id);
          }
        }).catch(()=>{if(revision(id)===rev)failures.add(id)}).finally(()=>{
          loading.delete(id);running--;
          if(current()){render();drain();}
        });
      }
    }
    function watch(id:string){
      visible.set(id,(visible.get(id)??0)+1);
      if(!recent.has(id) && !loading.has(id)){waiting.add(id);drain();}
      return ()=>{
        const count=visible.get(id)??0;
        if(count>1)visible.set(id,count-1);else visible.delete(id);
      };
    }
    function invalidate(id:string,target?:string){
      if(!current())return;
      if(target && target===view.current.selected)checkSelected.add(target);
      revisions.set(id,revision(id)+1);
      if(timers.has(id))return;
      if(!visible.has(id) && id!==view.current.bot){recent.delete(id);return;}
      timers.set(id,setTimeout(()=>{
        timers.delete(id);
        if(view.current.bot===id)version++;
        waiting.add(id);drain();render();
      },80));
    }
    function recover(){
      for(const id of visible.keys())invalidate(id,view.current.selected??undefined);
      for(const id of recent.keys())if(!visible.has(id))recent.delete(id);
    }
    function synchronize(s:Session,proposal:string) {
      return client!.proposal(s,proposal).then(split=>{
        check(s.bot_id);
        if(split.status!=="pending"){resolutions.set(proposal,split);render();}
        return split;
      });
    }
    const uncertain=new Set<string>();
    const actions:TopicActions={
      watch,find,get version(){return version},
      async page(id,status,offset){
        const page=await read(id,status,30,offset);
        render();
        return page;
      },
      async create(id,title){
        check(id);
        const seq=++view.current.sequence;
        const topic=await client!.create(id,title);
        check(id);
        remember(topic);invalidate(id);render();
        if(seq===view.current.sequence)view.current.navigate(topic.session_id,id);
      },
      async change(s,status){
        check(s.bot_id);
        const topic=await client!.change(s,status);
        check(s.bot_id);
        remember(topic);invalidate(s.bot_id);
        if(status==="archived" && view.current.selected===s.session_id && view.current.bot===s.bot_id){
          const main=mains.get(s.bot_id);
          if(main)view.current.navigate(main,s.bot_id);
        }
        render();
      },
      async open(id,target,link){
        check(id);
        const seq=++view.current.sequence;
        const proposal=link && link!=="split"?link.proposal:undefined;
        if(proposal){
          const main=mains.get(id)??mainSession(view.current.state!.sessions,id)?.session_id;
          if(target!==main)throw Error("Invalid source");
        }else if(link==="split" || rows.get(target)?.bot_id!==id || !rows.get(target)?.topic_status)await resolve(id,target);
        check(id);
        if(seq===view.current.sequence)view.current.navigate(target,id,proposal);
        render();
      },
      async decide(s,proposal,decision,title){
        const id=s.bot_id;
        check(id);
        if(busy.has(proposal) || resolutions.has(proposal))return;
        busy.add(proposal);
        const seq=++view.current.sequence;
        try{
          if(uncertain.has(proposal)){
            const split=await synchronize(s,proposal);
            uncertain.delete(proposal);
            if(split.status!=="pending"||seq!==view.current.sequence)return;
          }
          const result=await client!.decide(s,proposal,decision,title);
          check(id);
          const settled=resolutions.get(proposal)??view.current.state?.sessions.find(row=>row.session_id===s.session_id)
            ?.messages.find(m=>m.message_id===proposal)?.topic_split;
          if(settled && settled.status!=="pending" &&
            (settled.status!==result.topic_split.status || settled.session_id!==result.topic_split.session_id))return;
          resolutions.set(proposal,result.topic_split);
          if(result.session){
            const known=find(result.session.session_id);
            if(known && (known.topic_status==="archived" || known.deleting_at || known.is_main || known.bot_id!==id)){render();return;}
            if(!known?.topic_status)remember(result.session);
          }
          invalidate(id);render();
          // SSE can update or unmount the proposal before this HTTP receipt.
          // Navigation belongs to the window and selection that sent it.
          if(result.session && seq===view.current.sequence && view.current.selected===s.session_id)
            view.current.navigate(result.session.session_id,id);
        }catch(error){
          if(!current())return;
          uncertain.add(proposal);invalidate(id);
          const split=await synchronize(s,proposal);
          uncertain.delete(proposal);
          if(split.status==="pending")throw error;
        }finally{busy.delete(proposal);}
      },
    };
    return {actions,rows,recent,mains,tabs,positions,failures,resolutions,watch,invalidate,recover,
      async lookup(bot:string,id:string){
        try{await resolve(bot,id);render();}catch{ /* Unconfirmed sessions stay read-only. */ }
      },
      refreshProposal(id:string,proposal:string){
        const s=find(id);
        if(client && s?.is_main && !resolutions.has(proposal) &&
          view.current.state?.sessions.find(row=>row.session_id===id)?.messages.some(m=>m.message_id===proposal && m.topic_split))
          void synchronize(s,proposal).catch(()=>{});
      },
      mount(){disposed=false;drain();return ()=>{disposed=true;timers.forEach(clearTimeout);timers.clear();}},
    };
  },[client,owner,epoch.current]);
  useEffect(directory.mount,[directory]);
  useEffect(()=>{if(bot && !state?.offline)return directory.watch(bot)},[directory,bot,state?.offline]);
  const sessions=new Map((state?.sessions??[]).filter(s=>!s.user_id || s.user_id===owner).map(s=>[s.session_id,s]));
  const selectedRow=selected?sessions.get(selected):undefined;
  const recent=bot ? directory.recent.get(bot) : undefined;
  const ready=!!recent;
  useEffect(()=>{
    if(client && bot && ready && selected && !selectedRow?.topic_status && selectedRow?.is_main===false && !selectedRow.connector_kind &&
      !selectedRow.source_bot_id && !selectedRow.collaboration_id && !directory.rows.has(selected))
      void directory.lookup(bot,selected);
  },[directory,bot,selected,selectedRow?.is_main,selectedRow?.topic_status,ready]);
  const members=new Set(state?.bots.filter(b=>!b.deleting_at).map(b=>b.bot_id));
  useLayoutEffect(()=>{
    for(const id of directory.positions.keys()){
      const row=sessions.get(id);
      if(!row || row.deleting_at || !members.has(row.bot_id))directory.positions.delete(id);
    }
    for(const id of directory.tabs.keys())if(!members.has(id))directory.tabs.delete(id);
    for(const [id,row] of directory.rows)if(!members.has(row.bot_id))directory.rows.delete(id);
    for(const id of directory.recent.keys())if(!members.has(id)){
      directory.recent.delete(id);
      directory.mains.delete(id);
    }
  },[directory,state?.bots,state?.sessions]);
  for(const [id,topic] of directory.rows){
    if(!members.has(topic.bot_id))continue;
    const row=sessions.get(id);
    if(!row){sessions.set(id,topic);continue;}
    if(row.bot_id!==topic.bot_id || row.connector_kind || row.connector_id || row.external_chat_id ||
       (row.is_main!=null && row.is_main!==topic.is_main))continue;
    const newer=row.revision!==undefined ? row.revision>(topic.revision??0) : Date.parse(row.updated_at)>Date.parse(topic.updated_at);
    const updated=newer && row.revision!==undefined && row.closed_at!==undefined;
    const topic_status=updated && !topic.is_main ? (row.closed_at?"archived":"active") : topic.topic_status;
    sessions.set(id,{...row,is_main:topic.is_main,topic_status,closed_at:updated?row.closed_at:topic.closed_at,
      title:newer?row.title:topic.title});
  }
  if(directory.resolutions.size)for(const [id,s] of sessions){
    if(s.is_main)sessions.set(id,{...s,messages:s.messages.map(m=>{
      const split=directory.resolutions.get(m.message_id);
      return split && m.topic_split?.status==="pending"?{...m,topic_split:split}:m;
    })});
  }
  // Start with one bounded directory page. Later refreshes update row data only.
  const group=bot ? directory.tabs.get(bot) : undefined;
  const closedBeforeLoad=group ? group.closedBeforeLoad : new Set<string>();
  const seed=closedBeforeLoad && recent ? recent.filter(id=>!closedBeforeLoad.has(id)) : [];
  const open=new Set([...seed,...(group?.open ?? [])]);
  const active=selected ? sessions.get(selected) : undefined;
  if(active && active.bot_id===bot && !active.is_main)open.add(active.session_id);
  for(const id of open){
    const row=sessions.get(id);
    if(!row || row.bot_id!==bot || row.is_main || row.deleting_at || (row.topic_status==="archived" && selected!==id))open.delete(id);
  }
  const tabIds=bot && members.has(bot) ? [...open] : [];
  const main=bot && (directory.mains.get(bot) ?? mainSession(state?.sessions??[],bot)?.session_id);
  useLayoutEffect(()=>{
    if(!bot || !members.has(bot))return;
    const history=(group?.history ?? []).filter(id=>id!==selected && (id===main || open.has(id)));
    if(selected && (selected===main || open.has(selected)))history.push(selected);
    directory.tabs.set(bot,{open:tabIds,history,closedBeforeLoad:recent ? undefined : closedBeforeLoad});
  });
  function closeTab(id:string){
    const current=bot && directory.tabs.get(bot);
    if(!current || !current.open.includes(id))return;
    current.open=current.open.filter(key=>key!==id);
    current.history=current.history.filter(key=>key!==id);
    current.closedBeforeLoad?.add(id);
    if(id===selected){
      const next=current.history.at(-1) ?? main;
      if(next)view.current.navigate(next,bot);
    }
    render();
  }
  return {...directory,tabIds,closeTab,sessions:[...sessions.values()],actions:{...directory.actions,find:(id:string)=>sessions.get(id)}};
}
