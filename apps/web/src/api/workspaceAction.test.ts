import {expect,it} from "vitest";
import type {QuestionCard} from "./models";
import {isWorkspaceCard,validWorkspaceAction} from "./workspaceAction";

it("retired and malformed actions stay read-only",()=>{
  const card={kind:"workspace-action",task_id:"t",activity_id:"m",
    workspace_action:{proposal_id:"p",action:"trigger_update",target_id:"desk"}} as QuestionCard;
  expect(validWorkspaceAction(card)).toBe(true);
  for(const patch of [{action:"grant_working_folders"},{paths:["/a"]},{target_id:""}]){
    const old={...card,workspace_action:{...card.workspace_action,...patch}} as QuestionCard;
    expect(isWorkspaceCard(old)).toBe(true);
    expect(validWorkspaceAction(old)).toBe(false);
  }
});
