import {createContext, useContext} from "react";
import type {Message,Session,TopicSplit} from "./models";

export type TopicStatus = "active" | "archived";
export type TopicPage = {main_session:Session; items:Session[]; has_more:boolean};
type Decision = "accept" | "decline";
export interface TopicClient {
  list(botId:string,status:TopicStatus,limit:number,offset:number):Promise<TopicPage>;
  create(botId:string,title:string):Promise<Session>;
  change(session:Session,status:TopicStatus):Promise<Session>;
  decide(session:Session,proposalId:string,decision:Decision,title?:string):Promise<{topic_split:TopicSplit;session?:Session}>;
  proposal(session:Session,proposalId:string):Promise<TopicSplit>;
}

export interface TopicActions {
  watch(botId:string):()=>void;
  page(botId:string,status:TopicStatus,offset:number):Promise<Pick<TopicPage,"items"|"has_more">>;
  version:number;
  create(botId:string,title:string):Promise<void>;
  change(session:Session,status:TopicStatus):Promise<void>;
  decide(session:Session,proposalId:string,decision:Decision,title?:string):Promise<void>;
  open(botId:string,id:string,link?:"split"|{proposal:string}):Promise<void>;
  find(id:string):Session|undefined;
}

const unavailable=async()=>{throw Error("Unavailable")};
export const TopicsContext=createContext<TopicActions>({
  watch:()=>()=>{}, page:unavailable, version:0, create:unavailable, change:unavailable,
  decide:unavailable, open:unavailable, find:()=>undefined,
});
export const useTopics=()=>useContext(TopicsContext);
const text=(s:unknown):s is string=>typeof s==="string" && !!s.trim();
export const validTopicTitle=(s:string)=>text(s) && Array.from(s.trim()).length<=60;
export function validSplit(split:TopicSplit,id:string,source:string) {
  return text(id) && split?.proposal_id===id && validTopicTitle(split.title) && text(split.context_summary) &&
    (split.status==="accepted" ? text(split.session_id) && split.session_id!==source :
      (split.status==="declined" || split.status==="expired" || split.status==="pending") && split.session_id==null);
}

export function knownSplit(session:Session|undefined,id:string){
  const find=(page:Message[])=>page.find(m=>m.message_id===id)?.topic_split;
  const tail=session && find(session.messages);
  return tail && tail.status!=="pending" ? tail : session?.historyFocus && find(session.historyFocus.messages) || tail;
}

// Only a matching pending card can regress. Keep ordinary rows and page
// identities stable when a stream or a directory update touches another turn.
export function keepDecisions(rows:Message[],resolved:(id:string)=>TopicSplit|null|undefined) {
  let result=rows;
  rows.forEach((m,i)=>{
    if(m.topic_split?.status!=="pending" || m.topic_split.proposal_id!==m.message_id)return;
    const split=resolved(m.message_id);
    if(!split || split.status==="pending" || split.proposal_id!==m.message_id)return;
    if(result===rows)result=rows.slice();
    result[i]={...m,topic_split:split};
  });
  return result;
}

export function topicCard(m:Message,s:Session) {
  const {topic_split:split,topic_context:context,topic_message:directed}=m;
  if(m.role!=="assistant" || (m.status && m.status!=="sent") || m.secret_export_card || m.question_card || m.execution_route || m.task_card || m.resource_card ||
    [split,context,directed].filter(value=>value!=null).length!==1)return;
  if(split && s.is_main===true && validSplit(split,m.message_id,s.session_id))return "split";
  if(context && s.is_main===false && text(context.source_session_id) && context.source_session_id!==s.session_id &&
    text(context.proposal_id) && text(context.context_summary))return "context";
  if(directed && text(directed.source_session_id) && text(directed.source_bot_id) && typeof directed.ask==="boolean" &&
    (directed.conclusion==null || text(directed.conclusion)))return "message";
}

export function topicReadOnly(s?:Session) {
  return s?.topic_status==="archived" || (s?.is_main===false && !s.topic_status &&
    !s.connector_kind && !s.source_bot_id && !s.collaboration_id);
}
