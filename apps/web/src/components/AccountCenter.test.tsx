// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach,beforeEach,describe,expect,it,vi } from "vitest";
import { AccountCenter } from "./AccountCenter";
import { ToastProvider } from "./Toast";
import { AuthRequestError } from "../api/auth";
import { confirmation, type AccountRequest, type AccountProfile, type PersonalToken } from "../api/account";

const user={user_id:"test",name:"Taylor",email:"test@example.test"};
let host:HTMLDivElement,root:Root;
beforeEach(()=>{
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT",true);
  HTMLDialogElement.prototype.showModal=function(){this.open=true;};
  HTMLDialogElement.prototype.close=function(){this.open=false;};
  host=document.createElement("div");document.body.append(host);root=createRoot(host);
});
afterEach(()=>{act(()=>root.unmount());host.remove();vi.unstubAllGlobals();expect(document.querySelector("dialog")).toBeNull();});
const top=()=>[...document.querySelectorAll<HTMLDialogElement>("dialog[open]")].at(-1)!;
const click=async (label:string,container:ParentNode=top())=>{const button=[...container.querySelectorAll<HTMLButtonElement>("button")].find(b=>b.textContent?.trim()===label||b.getAttribute("aria-label")===label)!;expect(button).toBeTruthy();await act(async()=>button.click());};
const fill=async (input:HTMLInputElement,value:string)=>{await act(async()=>{Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value")!.set!.call(input,value);input.dispatchEvent(new Event("input",{bubbles:true}));});};
const profile:AccountProfile={id:user.user_id,name:user.name,email:user.email,email_verified:true,phone:"+12345678901",phone_verified:true};
const row=(name:string):PersonalToken=>({id:"pat",name,token_prefix:"prefix",admin_enabled:false,status:"active"});

describe("embedded account center",()=>{
  it("falls back to the email prefix and edits the nickname without opening avatar actions", async()=>{
    const updated = vi.fn();
    const request = vi.fn(async(path:string, method="GET", body?:object)=>{
      if(path.endsWith("personal-access-tokens"))return {personal_access_tokens:[]};
      if(method==="PATCH")return {...profile,...body};
      return {...profile,name:"  ",email_verified:false,phone:undefined,phone_verified:false};
    });
    await act(async()=>root.render(<AccountCenter signOut={async()=>true} account={user} preview={false} lang="en" close={()=>{}} deleted={async()=>{}} updated={updated} request={request as AccountRequest}/>));
    expect(top().querySelector(".profile-nickname strong")?.textContent).toBe("test");
    expect(top().querySelector(".account-contact-toggle[aria-label]")).toBeNull();
    expect(top().textContent).toContain("Unverified");
    expect(top().textContent).toContain("Not linked");
    await act(async()=>top().querySelector<HTMLButtonElement>(".profile-nickname")!.click());
    await fill(top().querySelector("input")!,"New name");
    await click("Save");
    expect(updated).toHaveBeenLastCalledWith({...profile,name:"New name"});
    expect(top().querySelector(".profile-nickname strong")?.textContent).toBe("New name");
  });
  it("expands just one mobile contact and routes unlink to its verification step",async()=>{
    const request=vi.fn(async(path:string)=>path==="/api/me" ? profile : {personal_access_tokens:[]}) as AccountRequest;
    await act(async()=>root.render(<AccountCenter signOut={async()=>true} account={user} preview={false} lang="en" close={()=>{}} deleted={async()=>{}} request={request}/>));
    const rows=top().querySelectorAll<HTMLButtonElement>(".account-contact-toggle");
    expect(rows).toHaveLength(2);
    expect([...rows].map(row=>row.getAttribute("aria-label"))).toEqual([`Email, Verified, ${profile.email}`,`Phone, Verified, ${profile.phone}`]);
    expect(top().querySelector(".profile-verified")).toBeNull();
    expect(top().textContent).not.toContain("Unlink");
    await act(async()=>rows[0].click());
    await act(async()=>rows[1].click());
    expect([...rows].map(row=>row.getAttribute("aria-expanded"))).toEqual(["false","true"]);
    await click("Unlink");
    expect(top().textContent).toContain("Unlink Phone");
    expect(top().textContent).toContain(profile.phone);
    expect(request).toHaveBeenCalledTimes(3);
    expect(request).toHaveBeenCalledWith("/api/me/invite-code", "GET");
  });
  it("replays a PAT creation after 428 and reveals the token only once",async()=>{
    let recent=false,tokens:PersonalToken[]=[];
    const request=vi.fn(async (path:string,method="GET",body?:object)=>{
      if(path==="/api/me")return profile;
      if(path==="/api/me/personal-access-tokens"&&method==="GET")return {personal_access_tokens:tokens};
      if(path==="/api/me/personal-access-tokens"&&method==="POST"){
        expect(body).toEqual({name:"CLI",expires_in_days:90});
        if(!recent)throw new AuthRequestError("reauthentication_required",428,0,"reauthentication_required");
        tokens=[row("CLI")];return {...tokens[0],token:"one-time-preview"};
      }
      if(path==="/api/reauth/verification-codes")return {identifier:"t***@example.test"};
      if(path==="/api/reauth"){expect(body).toEqual({verification_code:"123456"});recent=true;return {};}
      throw Error("Unexpected "+path);
    });
    await act(async()=>root.render(<ToastProvider lang="en"><AccountCenter signOut={async()=>true} account={user} preview={false} lang="en" close={()=>{}} deleted={async()=>{}} request={request as AccountRequest}/></ToastProvider>));
    await click("+ Create");
    await fill(top().querySelector("input")!,"CLI");
    await act(async()=>top().querySelector("form")!.dispatchEvent(new Event("submit",{bubbles:true,cancelable:true})));
    expect(top().textContent).toContain("Verify your identity");
    await fill(top().querySelector("input")!,"123456");
    await click("Verify and continue");
    expect(top().textContent).toContain("one-time-preview");
    const writeText=vi.fn();
    vi.stubGlobal("navigator",{clipboard:{writeText}});
    await click("Copy");
    expect(writeText).toHaveBeenCalledExactlyOnceWith("one-time-preview");
    expect(top().querySelector(".toast[data-passive] [role=status]")?.textContent).toBe("Copied");
    await click("Done");
    expect(top().textContent).not.toContain("one-time-preview");
    expect(top().textContent).toContain("CLI");
    expect(request.mock.calls.filter(([p,m])=>p.endsWith("personal-access-tokens")&&m==="POST")).toHaveLength(2);
  });
  it("verifies the old contact and target separately, hides unlink once only one verified contact remains",async()=>{
    const updated=vi.fn();
    let current={...profile};
    const request=vi.fn(async(path:string,_method="GET",body?:object)=>{
      if(path==="/api/me")return current;
      if(path.endsWith("personal-access-tokens"))return {personal_access_tokens:[]};
      if(path.endsWith("contact-changes")){expect(body).toEqual({action:"bind",contact_type:"email",verification_contact:"email"});return {id:"change",identifier:"t***@example.test",retry_after:60};}
      if(path.endsWith("verify-existing")){expect(body).toEqual({verification_code:"111111"});return {};}
      if(path.endsWith("target-code")){expect(body).toEqual({identifier:"new@example.test"});return {identifier:"n***@example.test",retry_after:60};}
      if(path.endsWith("confirm")){expect(body).toEqual({verification_code:"222222"});current={...current,email:"new@example.test",phone_verified:false};return current;}
      throw Error(path);
    });
    await act(async()=>root.render(<AccountCenter signOut={async()=>true} account={user} preview={false} lang="zh" close={()=>{}} deleted={async()=>{}} updated={updated} request={request as AccountRequest}/>));
    await act(async()=>top().querySelector<HTMLButtonElement>(".account-contact-toggle")!.click());
    await click("更换");
    await click("发送验证码");
    await fill(top().querySelector("input")!,"111111");await click("验证身份");
    await fill(top().querySelector("input[type=email]")!,"new@example.test");await click("发送验证码");
    await fill(top().querySelector("input[autocomplete=one-time-code]")!,"222222");await click("确认");
    expect(top().textContent).toContain("new@example.test");
    expect(top().textContent).not.toContain("解绑");
    expect(updated).toHaveBeenCalledWith(current);
  });
  it("keeps sign-out available after a failed profile load, without a deletion request",async()=>{
    const request=vi.fn(async()=>{throw Error("offline");});
    const signOut=vi.fn(async()=>true);
    await act(async()=>root.render(<AccountCenter account={user} lang="en" preview={false} close={()=>{}} signOut={signOut} deleted={async()=>{}} request={request}/>));
    expect(top().textContent).not.toContain("Delete Account");
    await click("Sign Out");await click("Cancel");
    expect(signOut).not.toHaveBeenCalled();
    await click("Sign Out");await click("Sign Out");
    expect(signOut).toHaveBeenCalledOnce();
    expect(request).toHaveBeenCalledOnce();
  });
  it.each(["zh","en"] as const)("gates deletion on the committed local phrase, session and code (%s)",async lang=>{
    const zh=lang==="zh", phrase=zh?confirmation:"I confirm account deletion";
    const deleted=vi.fn(async()=>{});
    let reject!:()=>void, writes=0;
    const request=vi.fn(async(path:string,_method="GET",body?:object)=>{
      if(path==="/api/me")return profile;
      if(path.endsWith("personal-access-tokens"))return {personal_access_tokens:[]};
      if(path.endsWith("verification-codes"))return {identifier:user.email};
      expect(path).toBe("/api/me/deletion");
      expect(body).toEqual({identifier:user.email,confirmation,verification_code:"123456"});
      writes++;
      return new Promise((_,fail)=>{reject=()=>fail(new AuthRequestError("invalid",400,0,"invalid_verification_code"));});
    });
    await act(async()=>root.render(<AccountCenter account={user} preview={false} lang={lang} close={()=>{}} signOut={async()=>true} deleted={deleted} request={request as AccountRequest}/>));
    const open=()=>click(zh?"注销账号":"Delete Account");
    await open();
    expect(top().textContent).toContain(zh?"你电脑上的本地项目文件不受影响。":"Local project files on your computer won’t be affected.");
    const [identifier,input]=top().querySelectorAll("input");
    const send=top().querySelector<HTMLButtonElement>(".modal-body button")!;
    await fill(identifier,user.email);
    for(const wrong of ["", phrase.slice(1), phrase+" ", " "+phrase, phrase+"!", zh?"我确认注销帐号":phrase.toLowerCase()]){
      await fill(input,wrong);
      expect(send.disabled).toBe(true);
    }
    await fill(input,phrase);
    await act(async()=>send.click());
    const confirm=top().querySelector<HTMLButtonElement>(".danger")!;
    expect(confirm.disabled).toBe(true);
    await fill(top().querySelectorAll("input")[2],"123456");
    expect(confirm.disabled).toBe(false);
    act(()=>{input.dispatchEvent(new CompositionEvent("compositionstart",{bubbles:true}));});
    expect(confirm.disabled).toBe(true);
    act(()=>{input.dispatchEvent(new CompositionEvent("compositionend",{bubbles:true}));});
    await fill(input,phrase+" ");
    expect(confirm.disabled).toBe(true);
    await fill(input,phrase);
    expect(writes).toBe(0);
    sessionStorage.setItem("skiff.auth.session",JSON.stringify({loginId:"another",expiresAt:Date.now()+60000}));
    try {await act(async()=>confirm.click());expect(writes).toBe(0);}
    finally {sessionStorage.removeItem("skiff.auth.session");}
    await act(async()=>{confirm.click();confirm.click();});
    expect(writes).toBe(1);
    expect(confirm.disabled).toBe(true);
    await act(async()=>reject());
    expect(top().querySelector('[role="alert"]')?.textContent).toContain(zh?"验证码错误":"Incorrect verification code");
    expect(deleted).not.toHaveBeenCalled();
    await click(zh?"取消":"Cancel");
    await open();
    expect(top().querySelectorAll("input")[1].value).toBe("");
    expect(writes).toBe(1);
  });
  it("requires the verified identifier, exact confirmation and deletion verification code",async()=>{
    const deleted=vi.fn(async()=>{});
    const request=vi.fn(async(path:string,_method="GET",body?:object)=>{
      if(path==="/api/me")return profile;
      if(path.endsWith("personal-access-tokens"))return {personal_access_tokens:[]};
      if(path.endsWith("verification-codes")){expect(body).toEqual({identifier:user.email,confirmation});return {identifier:"t***@example.test"};}
      expect(body).toEqual({identifier:user.email,confirmation,verification_code:"123456"});return {};
    });
    await act(async()=>root.render(<AccountCenter signOut={async()=>true} account={user} preview={false} lang="zh" close={()=>{}} deleted={deleted} request={request as AccountRequest}/>));
    await click("注销账号");
    const [identifier,phrase]=top().querySelectorAll("input");
    await fill(identifier,user.email);await fill(phrase,confirmation);
    await click("发送验证码");
    await fill(top().querySelectorAll("input")[2],"123456");await click("确认注销");
    expect(deleted).toHaveBeenCalledOnce();
  });
});
it("replays a PAT revocation only after validating recent authentication",async()=>{
  let recent=false,tokens=[row("CLI")];
  const request=vi.fn(async(path:string,method="GET",body?:object)=>{
    if(path==="/api/me")return profile;
    if(path.endsWith("personal-access-tokens")&&method==="GET")return {personal_access_tokens:tokens};
    if(path.endsWith("/pat")&&method==="DELETE"){
      if(!recent)throw new AuthRequestError("reauthentication_required",428,0,"reauthentication_required");
      tokens=[];return {};
    }
    if(path.endsWith("verification-codes"))return {identifier:"t***@example.test"};
    if(path==="/api/reauth"){expect(body).toEqual({verification_code:"123456"});recent=true;return {};}
    throw Error(path);
  });
  await act(async()=>root.render(<AccountCenter signOut={async()=>true} account={user} preview={false} lang="en" close={()=>{}} deleted={async()=>{}} request={request as AccountRequest}/>));
  await click("Revoke token CLI");expect(top().textContent).toContain("Apps using this token");
  await click("Revoke");expect(top().textContent).toContain("Verify your identity");
  await fill(top().querySelector("input")!,"123456");await click("Verify and continue");
  expect(top().querySelector(".account-token")).toBeNull();
  expect(request.mock.calls.filter(([_,m])=>m==="DELETE")).toHaveLength(2);
});

it.each([true, false])("shows the new operations link only for an Identity admin (admin=%s)", async admin=>{
  const request=vi.fn(async()=>({...profile, is_admin:admin})) as unknown as AccountRequest;
  await act(async()=>root.render(<AccountCenter signOut={async()=>true} account={user} preview={false} lang="zh" close={()=>{}} deleted={async()=>{}} request={request}/>));
  const entry=top().querySelector<HTMLAnchorElement>(".account-operations-link");
  if(admin) {
    expect(entry?.textContent).toContain("管理后台");
    expect(new URL(entry!.href).pathname).toBe("/operations/");
    expect(entry?.rel).toBe("noopener noreferrer");
  } else expect(entry).toBeNull();
});

describe("personal invitations", () => {
  const renderInvites = async (invite: object) => {
    const request = vi.fn(async (path: string, method = "GET") => {
      if (path === "/api/me") return profile;
      if (path === "/api/me/personal-access-tokens") return {personal_access_tokens:[]};
      if (path.startsWith("/api/me/invite-code")) return method === "POST" ? {
        ...invite, invite_code:{active:true,status:"active",code:"ABC23456",effective_max_uses:3}
      } : invite;
      throw new Error("Unexpected endpoint");
    });
    await act(async()=>root.render(<AccountCenter signOut={async()=>true} account={user} preview={false} lang="zh" close={()=>{}} deleted={async()=>{}} request={request as AccountRequest}/>));
    return request;
  };
  it("hides when disabled and no history exists",async()=>{
    await renderInvites({enabled:false,registration_mode:"open",user_invite_quota:0,invite_code:null,uses:[]});
    expect(top().textContent).not.toContain("我的邀请码");
  });
  it("claims only on request and copies the code and gateway link",async()=>{
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator",{clipboard:{writeText}});
    const request = await renderInvites({enabled:true,registration_mode:"invite_only",user_invite_quota:3,invite_code:null,used_count:0,uses:[],total:0});
    expect(request.mock.calls.some(([,method])=>method==="POST")).toBe(false);
    await click("领取邀请码");
    expect(request.mock.calls.filter(([,method])=>method==="POST")).toHaveLength(1);
    await click("复制邀请码");
    await click("复制邀请链接");
    expect(writeText.mock.calls[0][0]).toBe("ABC23456");
    expect(new URL(writeText.mock.calls[1][0]).searchParams.get("invite")).toBe("ABC23456");
  });
  it.each(["revoked","exhausted","disabled"])("keeps %s history read-only even if a stale code was returned",async status=>{
    await renderInvites({enabled:status!=="disabled",registration_mode:"invite_only",user_invite_quota:status==="disabled"?0:1,
      invite_code:{active:false,status,code:"STALE234",effective_max_uses:status==="disabled"?0:1},used_count:2,
      uses:[{invited_user_id:"invited-user",used_at:"2026-01-01T00:00:00Z"}],total:1});
    expect(top().textContent).toContain("我的邀请码");
    expect(top().textContent).toContain("invited-user");
    if (status==="disabled") expect(top().textContent).toContain("已邀请 2 人");
    expect(top().textContent).not.toMatch(/STALE234|复制邀请|领取邀请码/);
  });
});
