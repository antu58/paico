import { accountFetch, AuthRequestError, gateway } from "./auth";
import { desktop } from "../desktop";
import { operationsPath } from "../routes";
import type { Account } from "./models";

export type AccountProfile = { id: string; name: string; email?: string; email_verified: boolean; phone?: string; phone_verified: boolean; is_admin?: boolean; disabled?: boolean };
// The Identity profile (not a locally decoded token) supplies the admin flag.
export function operationsUrl(profile: AccountProfile, preview: boolean): string | undefined {
  return !desktop && !preview && profile.is_admin === true && !profile.disabled
    ? new URL(operationsPath, gateway).href : undefined;
}
export type PersonalToken = { id: string; name: string; token_prefix: string; admin_enabled: boolean; expires_at?: string; last_used_at?: string; status: string; token?: string };
export type CodeReceipt = { id?: string; identifier: string; retry_after?: number };
export type AccountRequest = <T>(path: string, method?: string, body?: object) => Promise<T>;
export const accountRequest: AccountRequest = async (path, method = "GET", body) => {
  const response = await accountFetch(path, {method, headers: {Accept:"application/json", "Content-Type":"application/json"}, ...(body ? {body:JSON.stringify(body)} : {})});
  const data = await response.json().catch(() => ({}));
  if (!response.ok) throw new AuthRequestError(data.error_description || data.error || "Account request failed", response.status, Number(response.headers.get("Retry-After")) || 0, data.error, data.error_description, path);
  return data;
};
export const needsReauthentication = (e: unknown) => e instanceof AuthRequestError && e.status === 428 && e.code === "reauthentication_required";
export const confirmation = "我确认注销账号";

// A self-contained, non-networked account for the preview workspace.
const previewAccounts=new Map<string,AccountRequest>();
export function previewAccount(account: Account): AccountRequest {
  const existing=previewAccounts.get(account.user_id);if(existing)return existing;
  let profile: AccountProfile = {id:account.user_id,name:account.name,email:account.email,email_verified:true,phone:"+8613800000000",phone_verified:true};
  let tokens: PersonalToken[] = [{id:"preview-pat",name:"CLI",token_prefix:"skiff_pat_••••",admin_enabled:false,status:"active",expires_at:new Date(Date.now()+90*86400000).toISOString()}];
  let recentUntil = 0;
  let change: {contact_type:"email"|"phone";action:string;verification_contact:string;identifier?:string};
  const request:AccountRequest=async <T>(path:string,method="GET",body?:object):Promise<T> => {
    const b=body as Record<string,string|number>|undefined;
    let result:unknown = {};
    const verify=()=>{if(!/^\d{6}$/.test(String(b?.verification_code)))throw new AuthRequestError("invalid_verification_code",400,0,"invalid_verification_code");};
    if(path==="/api/me") {
      if(method==="PATCH")profile={...profile,name:String(b?.name)};
      result=profile;
    } else if(path==="/api/me/personal-access-tokens" && method==="GET")result={personal_access_tokens:tokens};
    else if(path.startsWith("/api/me/personal-access-tokens")) {
      if(Date.now()>=recentUntil)throw new AuthRequestError("reauthentication_required",428,0,"reauthentication_required");
      if(method==="POST"){
        const token="preview-only-"+crypto.randomUUID(),days=Number(b?.expires_in_days);
        const row:PersonalToken={id:crypto.randomUUID(),name:String(b?.name),token_prefix:token.slice(0,16),admin_enabled:false,status:"active",...(days?{expires_at:new Date(Date.now()+days*86400000).toISOString()}: {})};
        tokens=[...tokens,row];result={...row,token};
      }else tokens=tokens.filter(t=>t.id!==path.split("/").at(-1));
    } else if(path==="/api/reauth/verification-codes")result={identifier:profile.email||profile.phone||""};
    else if(path==="/api/reauth"){verify();recentUntil=Date.now()+300_000;}
    else if(path==="/api/me/contact-changes"){
      change=b as typeof change;result={id:"preview-change",identifier:profile[change.verification_contact as "email"|"phone"]||profile[change.contact_type],retry_after:60};
    }else if(path.endsWith("/verify-existing"))verify();
    else if(path.endsWith("/target-code")){change.identifier=String(b?.identifier);result={identifier:change.identifier,retry_after:60};}
    else if(path.endsWith("/confirm")){
      if(change.action==="bind")verify();
      profile={...profile,[change.contact_type]:change.action==="unbind"?undefined:change.identifier,[change.contact_type+"_verified"]:change.action==="bind"};result=profile;
    }else if(path==="/api/me/deletion/verification-codes")result={identifier:b?.identifier};
    else if(path==="/api/me/deletion"){verify();previewAccounts.delete(account.user_id);}
    return result as T;
  };
  previewAccounts.set(account.user_id,request);return request;
}
