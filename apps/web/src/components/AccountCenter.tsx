import {StorageEntry, StorageView} from "./Storage";
import {desktop} from "../desktop";
import { useCooldown } from "./useCooldown";
import {HostExtension, type HostExtensions} from "./HostExtensions";
import { PersonalInvite } from "./PersonalInvite";
import { useCopyText } from "./useCopyText";
import { useToast } from "./Toast";
import { recoverRead } from "../api/recoverRead";
import { useEffect, useState, useRef } from "react";
import { Copy, Trash2, ExternalLink, ChevronRight } from "lucide-react";
import { Modal, Field } from "./ui";
import { DialogActions } from "./overlays";
import { accountRequest, confirmation, needsReauthentication, previewAccount, operationsUrl, type AccountProfile, type AccountRequest, type CodeReceipt, type PersonalToken } from "../api/account";
import { authGeneration, authIdentity, AuthRequestError } from "../api/auth";
import type { Account, UserProfile } from "../api/models";
import { UserAvatar, UserAvatarEditor } from "./UserAvatar";
import { phoneIdentifier, splitPhoneInput } from "../api/phoneNumber";
import { PhoneNumberField } from "./PhoneNumberField";

type Lang = "zh"|"en";
type Contact = "email"|"phone";
type T = (zh:string,en:string)=>string;
const sixDigits = (s:string)=>/^\d{6}$/.test(s);
const contactLabel=(kind:Contact,t:T)=>kind==="email"?t("邮箱","Email"):t("手机号","Phone");
function message(error:unknown,t:T) {
  const e=error instanceof AuthRequestError?error:undefined;
  if(e?.status===429)return t("发送过于频繁，请稍后重试。","Too many requests. Try again shortly.");
  if(e?.code==="invalid_verification_code"||e?.code==="reauthentication_failed"||e?.code==="invalid verification code")return t("验证码错误，请核对后重试。","Incorrect verification code. Please try again.");
  if(e?.code==="code_expired"||e?.code==="change_expired")return t("验证码或流程已过期，请重新开始。","Code or request expired. Start again.");
  if(e?.code==="identifier_in_use"||e?.code==="already_bound")return t("该联系方式已绑定。","This contact is already linked.");
  if(e?.code==="invalid_identifier")return t("请输入有效的联系方式。","Enter a valid contact.");
  if(e?.code==="delivery_failed")return t("验证码发送失败，请核对联系方式后重试。","Could not send a verification code. Check the contact and try again.");
  if(e?.code==="last_login_contact")return t("请至少保留一个已验证的联系方式。","Keep at least one verified contact.");
  if(e?.code==="verified_contact_required")return t("当前账号没有已验证的联系方式，请联系管理员。","Contact your administrator to verify your account.");
  if(e?.code==="account_relogin_required"||e?.code==="browser_session_required"||e?.status===401)return t("请重新登录后访问账号中心。","Sign in again to access your account.");
  if(e?.code==="reauthentication_unavailable")return t("没有已验证的联系方式，请先验证联系方式。","Verify a contact before continuing.");
  if(e?.status===403)return t("暂时无法访问账号中心，请检查账号权限。","Account access is unavailable. Check your account permissions.");
  return t("操作未完成，请检查输入或稍后重试。","Unable to complete the request. Check your input or try again.");
}
function useAction(t:T, notify?: (text:string) => void) {
  const lock=useRef(false),[busy,setBusy]=useState(false),[error,setError]=useState("");
  async function run(task:()=>Promise<void>,onError?:(e:unknown)=>void) {
    if(lock.current)return;
    lock.current=true;setBusy(true);setError("");
    try{await task();}catch(e){(notify ?? setError)(message(e,t));onError?.(e);}finally{lock.current=false;setBusy(false);}
  }
  return {busy,error,run,setError};
}
function CodeField({code,setCode,t,disabled=false}:{code:string;setCode:(v:string)=>void;t:T;disabled?:boolean}) {
  return <Field label={t("验证码","Verification code")}><input inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} disabled={disabled} onChange={e=>setCode(e.target.value.replace(/\D/g,""))} placeholder={t("六位验证码","Six-digit code")}/></Field>;
}
function ErrorLine({error}:{error:string}) {return error?<p className="danger-text small" role="alert">{error}</p>:null;}

export function AccountCenter({hostSlots,account,lang,preview,close,signOut,deleted,request:provided,updated,userProfile,avatarUrl,offline=false,onUploadAvatar,onDeleteAvatar}:{hostSlots?:HostExtensions;account:Account;lang:Lang;preview:boolean;close:()=>void;signOut:()=>Promise<boolean>;deleted:()=>Promise<void>;request?:AccountRequest;updated?:(profile:AccountProfile)=>void;userProfile?:UserProfile|null;avatarUrl?:string|null;offline?:boolean;onUploadAvatar?:(file:File)=>Promise<void>;onDeleteAvatar?:()=>Promise<void>}) {
  const t:T=(zh,en)=>lang==="zh"?zh:en;
  const [request]=useState(()=>provided||(preview?previewAccount(account):accountRequest));
  const [editing,setEditing]=useState(false);
  const [profile,setProfile]=useState<AccountProfile>(),[tokens,setTokens]=useState<PersonalToken[]>([]);
  const [name,setName]=useState("");
  const {show} = useToast();
  const copy = useCopyText(lang, true);
  const setToast = (text: string) => show(text, {tone:"success"});
  const [expandedContact,setExpandedContact]=useState<Contact>();
  const [contact,setContact]=useState<{kind:Contact;action:"bind"|"unbind"}>();
  const [action,setAction]=useState<"signOut"|"delete">(),[create,setCreate]=useState(false),[revoke,setRevoke]=useState<PersonalToken>();
  const [secret,setSecret]=useState(""),[reauth,setReauth]=useState<{receipt:CodeReceipt;replay:()=>Promise<void>}>();
  const {busy,error,run,setError}=useAction(t);
  const loadTokens=async()=>{const data=await request<{personal_access_tokens:PersonalToken[]}>("/api/me/personal-access-tokens");setTokens(data.personal_access_tokens||[]);};
  useEffect(()=>recoverRead(async () => {
    const profile = await request<AccountProfile>("/api/me");
    const data = await request<{personal_access_tokens:PersonalToken[]}>("/api/me/personal-access-tokens");
    return {profile, tokens:data.personal_access_tokens || []};
  }, ({profile,tokens})=>{
    setProfile(profile);setName(profile.name);updated?.(profile);setTokens(tokens);
  }, e=>setError(message(e,t))),[]);
  const saved=(p:AccountProfile)=>{setProfile(p);setName(p.name);updated?.(p);setToast(t("已保存","Saved"));};
  async function patOperation(operation:()=>Promise<void>) {
    try{await operation();}catch(e){
      if(!needsReauthentication(e))throw e;
      const receipt=await request<CodeReceipt>("/api/reauth/verification-codes","POST",{});
      setCreate(false);setRevoke(undefined);setReauth({receipt,replay:operation});
    }
  }
  const operationsHref = profile && operationsUrl(profile, preview);
  const date=(value?:string)=>value?new Date(value).toLocaleDateString(lang==="zh"?"zh-CN":"en-US"):t("—","—");
  const nickname = profile?.name?.trim() || profile?.email?.split("@")[0] || profile?.phone || account.email?.split("@")[0] || account.user_id;
  const [storage,setStorage]=useState(false);
  return <Modal className={"account-center-modal profile-canvas profile-dialog"+(storage?" storage-account":"")} title={t("账号中心","Account Center")} close={close} closeLabel={t("关闭","Close")}>
    {storage && <StorageView origin={t("账号中心","Account Center")} close={()=>{
      setStorage(false);requestAnimationFrame(()=>document.querySelector<HTMLButtonElement>(".account-center-content .storage-entry")?.focus({preventScroll:true}));
    }}/>}
    <section className="account-center-content" style={storage?{display:"none"}:undefined}>
      {profile ? <>
        <div className="profile-card">
          <div className="account-name-row">
            {onUploadAvatar && onDeleteAvatar ?
              <UserAvatarEditor lang={lang} name={nickname} profile={userProfile} avatarUrl={avatarUrl}
                offline={offline} onUpload={onUploadAvatar} onDelete={onDeleteAvatar}/> :
              <UserAvatar avatarUrl={avatarUrl} fallback={nickname.slice(0,1)}/>}
            <button className="profile-nickname" onClick={()=>{setName(profile.name || "");setEditing(true);}}>
              <span className="profile-name"><strong>{nickname}</strong><small>{t("昵称 · 点击修改","Nickname · Tap to edit")}</small></span>
              <ChevronRight size={16}/>
            </button>
          </div>
          {(["email","phone"] as const).map(kind=>{
            const label = contactLabel(kind,t);
            const verified = profile[kind] && (kind === "email" ? profile.email_verified : profile.phone_verified);
            const expanded = expandedContact === kind;
            const action = !profile[kind] ? t("绑定","Link") : verified ? t("更换","Change") : t("验证","Verify");
            return <div key={kind} className="account-contact">
              <button type="button" className="account-contact-toggle" aria-expanded={expanded}
                aria-label={verified ? `${label}${t("，已验证，",", Verified, ")}${profile[kind]}` : undefined}
                onClick={()=>setExpandedContact(expanded ? undefined : kind)}>
                <span>{label}</span>
                <span className="profile-contact-value">{verified ? profile[kind] : profile[kind] ? t("未验证","Unverified") : t("未绑定","Not linked")}</span>
                <ChevronRight size={16} aria-hidden="true"/>
              </button>
              {expanded && <div className="account-row-actions">
                <button onClick={()=>setContact({kind,action:"bind"})}>{action}</button>
                {profile.email_verified && profile.phone_verified &&
                  <button className="danger-text" onClick={()=>setContact({kind,action:"unbind"})}>{t("解绑","Unlink")}</button>}
              </div>}
            </div>;
          })}
        </div>
        {!desktop && <StorageEntry open={()=>setStorage(true)}/>}
        {!preview && <PersonalInvite key={profile.id} request={request} lang={lang}/>}
        {operationsHref && <a className="profile-card profile-item account-operations-link" href={operationsHref} target="_blank" rel="noopener noreferrer">{t("管理后台","Operations")}<ExternalLink size={14}/></a>}
      </> : !error && <p className="muted">{t("加载中…","Loading…")}</p>}
      {hostSlots && <HostExtension extensions={hostSlots} slot="account.extensions" lang={lang}/>}
      <button className="profile-card profile-signout" onClick={()=>setAction("signOut")}>{t("退出登录","Sign Out")}</button>
      {profile && <>
        <header className="account-content-heading"><h3>{t("个人访问令牌","Personal access tokens")}</h3>
          <button disabled={busy} onClick={()=>setCreate(true)}>{t("+ 创建","+ Create")}</button>
        </header>
        <div className="profile-card">
          {tokens.length ? <div className="account-token-list">
            {tokens.map(token=><article className="account-token" key={token.id}>
              <div className="account-token-heading">
                <strong>{token.name}</strong>
                <span className="muted small">{token.status==="active" ? t("有效","Active") : t("已过期","Expired")}</span>
                <button className="icon-button" aria-label={t("撤销令牌","Revoke token")+" "+token.name} onClick={()=>setRevoke(token)}>
                  <Trash2 size={15}/>
                </button>
              </div>
              <code>{token.token_prefix}</code>
              <dl>
                <div><dt>{t("权限","Permissions")}</dt><dd>{token.admin_enabled ? t("管理员","Admin") : t("个人访问","Personal access")}</dd></div>
                <div><dt>{t("有效期","Expires")}</dt><dd>{token.expires_at ? date(token.expires_at) : t("长期有效","Never")}</dd></div>
                <div><dt>{t("最后使用","Last used")}</dt><dd>{token.last_used_at ? date(token.last_used_at) : t("从未使用","Never used")}</dd></div>
              </dl>
            </article>)}
          </div> : !error && <p className="account-empty">{busy ? t("加载中…","Loading…") : t("暂无访问令牌","No access tokens")}</p>}
        </div>
      </>}
      <ErrorLine error={error}/>
      {profile && <div className="account-delete-row"><button onClick={()=>setAction("delete")}>{t("注销账号","Delete Account")}</button></div>}
    </section>
    {editing && profile && <Modal title={t("修改昵称","Edit nickname")} closeLabel={t("关闭","Close")} close={()=>setEditing(false)}
      dismissible={!busy} onSubmit={e=>{e.preventDefault();if (!name.trim() || name.trim()===profile.name) return;
        void run(async()=>{
          try { saved(await request<AccountProfile>("/api/me","PATCH",{name:name.trim()}));setEditing(false); }
          catch (cause) { show(message(cause,t), {tone:"error"}); }
        });
      }}>
      <Field label={t("昵称","Display name")}><input autoComplete="nickname" value={name} required onChange={e=>setName(e.target.value)}/></Field>
      <DialogActions><button className="primary" disabled={busy||!name.trim()||name.trim()===profile.name}>{t("保存","Save")}</button></DialogActions>
    </Modal>}
    {contact&&profile&&<ContactDialog key={contact.kind+contact.action} profile={profile} {...contact} t={t} request={request} close={()=>setContact(undefined)} saved={p=>{saved(p);setContact(undefined);}}/>}
    {action==="signOut" && <SignOutDialog t={t} close={()=>setAction(undefined)} signOut={signOut}/>}
    {action==="delete" && profile && <DeletionDialog profile={profile} t={t} request={request} close={()=>setAction(undefined)} deleted={deleted}/>}
    {create&&<CreateTokenDialog t={t} close={()=>setCreate(false)} create={(name,days)=>patOperation(async()=>{const {token,...metadata}=await request<PersonalToken>("/api/me/personal-access-tokens","POST",{name,expires_in_days:days});setCreate(false);setSecret(token||"");setTokens(current=>[...current.filter(row=>row.id!==metadata.id),metadata]);await loadTokens().catch(()=>{});})}/>}
    {revoke&&<ConfirmRevoke t={t} token={revoke} close={()=>setRevoke(undefined)} revoke={()=>patOperation(async()=>{await request("/api/me/personal-access-tokens/"+encodeURIComponent(revoke.id),"DELETE");setRevoke(undefined);setTokens(current=>current.filter(row=>row.id!==revoke.id));await loadTokens().catch(()=>{});setToast(t("令牌已撤销","Token revoked"));})}/>}
    {reauth&&<ReauthDialog t={t} request={request} receipt={reauth.receipt} close={()=>setReauth(undefined)} replay={async()=>{await reauth.replay();setReauth(undefined);}}/>}
    {secret&&<Modal title={t("个人访问令牌","Personal access token")} close={()=>setSecret("")} closeLabel={t("关闭","Close")}><p>{t("请立即复制并妥善保存，此令牌只显示一次。","Copy and store this token securely. It is shown only once.")}</p><div className="account-secret"><code>{secret}</code><button className="icon-button" aria-label={t("复制","Copy")} onClick={()=>void copy(secret)}><Copy size={17}/></button></div><DialogActions><button className="primary" onClick={()=>setSecret("")}>{t("完成","Done")}</button></DialogActions></Modal>}
  </Modal>;
}

function ContactDialog({kind,action,profile,t,request,close,saved}:{kind:Contact;action:"bind"|"unbind";profile:AccountProfile;t:T;request:AccountRequest;close:()=>void;saved:(p:AccountProfile)=>void}) {
  const contacts=([["email",profile.email,profile.email_verified],["phone",profile.phone,profile.phone_verified]] as const).filter(c=>c[1]&&c[2]);
  const [existing,setExisting]=useState<Contact|"">(action==="unbind"?kind:contacts[0]?.[0]||"");
  const verified = kind === "email" ? profile.email_verified : profile.phone_verified;
  const initial = verified ? "" : profile[kind] || "";
  const [step,setStep]=useState<"start"|"existing"|"target"|"unbind-confirm">("start");
  const [receipt,setReceipt]=useState<CodeReceipt>();
  const [targetReceipt,setTargetReceipt]=useState<CodeReceipt>();
  const [email,setEmail]=useState(initial);
  const [phone,setPhone]=useState(() => splitPhoneInput(initial));
  const [code,setCode]=useState("");
  const [remaining,cooldown]=useCooldown();
  const {busy,error,run,setError}=useAction(t);
  const onSendError=(e:unknown)=>{if(e instanceof AuthRequestError&&e.status===429)cooldown(e.retryAfter||60);};
  const path=()=>"/api/me/contact-changes/"+encodeURIComponent(receipt!.id!);
  const sendExisting=()=>run(async()=>{
    const r=await request<CodeReceipt>("/api/me/contact-changes","POST",{action,contact_type:kind,verification_contact:existing});
    setReceipt(r); setCode(""); setStep("existing"); cooldown(r.retry_after ?? 60);
  },onSendError);
  const verifyExisting=()=>run(async()=>{
    await request(path()+"/verify-existing","POST",{verification_code:code});
    setCode(""); setStep(action==="unbind"?"unbind-confirm":"target"); cooldown(0);
  });
  function resetTargetCode() {
    setTargetReceipt(undefined); setCode(""); setError("");
  }
  function sendTarget() {
    if (busy || remaining) return;
    const identifier = kind === "phone" ? phoneIdentifier(phone) : email.trim();
    if (!identifier) {
      setError(kind === "phone" ? t("请检查手机号和区号。", "Check the phone number and calling code.") : t("请输入邮箱地址。", "Enter an email address."));
      return;
    }
    return run(async()=>{
      resetTargetCode();
      const r=await request<CodeReceipt>(path()+"/target-code","POST",{identifier});
      setTargetReceipt(r); cooldown(r.retry_after ?? 60);
    }, e => {
      onSendError(e);
      if (kind === "phone" && e instanceof AuthRequestError && e.code === "delivery_failed") {
        setError(t("短信发送失败，请核对区号和号码后重试。", "Could not send a text message. Check the calling code and number, then try again."));
      }
    });
  }
  const finish=()=>run(async()=>{
    saved(await request<AccountProfile>(path()+"/confirm","POST",action==="unbind"?{}:{verification_code:code}));
  });
  const title = action === "unbind" ? t("解绑", "Unlink ") : !profile[kind] ? t("绑定", "Link ") : verified ? t("更换", "Change ") : t("验证", "Verify ");
  const sendLabel = remaining ? t(`${remaining} 秒后重发`, `Resend in ${remaining}s`) : t("发送验证码", "Send code");

  return <Modal title={title+contactLabel(kind,t)} close={close} closeLabel={t("关闭","Close")} dismissible={!busy}>
    {step === "start" && (action === "unbind" ? <p>{t("解绑前请验证这项联系方式。", "Verify this contact before unlinking.")} {profile[kind]}</p>
      : existing ? <Field label={t("用已验证的联系方式确认身份", "Verify your identity using")}><select value={existing} disabled={busy} onChange={e=>setExisting(e.target.value as Contact)}>
        {contacts.map(c=><option key={c[0]} value={c[0]}>{contactLabel(c[0],t)} · {c[1]}</option>)}
      </select></Field> : <p>{t("当前账号没有已验证的联系方式，请联系管理员。", "Contact your administrator to verify your account.")}</p>)}
    {step === "existing" && <>
      <p role="status">{t("身份验证码已发送至", "Identity verification code sent to")} {receipt?.identifier}</p>
      <CodeField code={code} setCode={setCode} t={t} disabled={busy}/>
      <button type="button" className="text-button" disabled={busy||remaining>0} onClick={()=>void sendExisting()}>{remaining ? sendLabel : t("重新发送", "Resend")}</button>
    </>}
    {step === "unbind-confirm" && <p>{t("确认解绑","Confirm unlinking")} {profile[kind]}{t("？解绑后仍可使用另一项已验证联系方式登录。","? You can still sign in using your other verified contact.")}</p>}
    {step === "target" && <>
      {kind === "phone" ? <PhoneNumberField label={t("新手机号", "New phone number")} value={phone} disabled={busy} t={t}
        onChange={value=>{setPhone(value);resetTargetCode();}}/> : <Field label={t("新邮箱", "New email")}>
        <input type="email" autoComplete="email" value={email} disabled={busy} onChange={e=>{setEmail(e.target.value);resetTargetCode();}}/>
      </Field>}
      <div className="login-code-row account-contact-code-row">
        <CodeField code={code} setCode={setCode} t={t} disabled={busy||!targetReceipt}/>
        <button type="button" className="secondary" disabled={busy||remaining>0||!(kind === "phone" ? phone.number : email).trim()}
          onClick={()=>void sendTarget()}>{!remaining&&targetReceipt ? t("重新发送", "Resend") : sendLabel}</button>
      </div>
      {targetReceipt && <p role="status">{t("验证码已发送至", "Code sent to")} {targetReceipt.identifier}</p>}
    </>}
    <ErrorLine error={error}/>
    <DialogActions>
      <button className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
      {step === "start" && <button className="primary" disabled={busy||!existing||remaining>0} onClick={()=>void sendExisting()}>{sendLabel}</button>}
      {step === "existing" && <button className="primary" disabled={busy||!sixDigits(code)} onClick={()=>void verifyExisting()}>{t("验证身份", "Verify identity")}</button>}
      {step === "target" && <button className="primary" disabled={busy||!targetReceipt||!sixDigits(code)} onClick={()=>void finish()}>{t("确认", "Confirm")}</button>}
      {step === "unbind-confirm" && <button className="primary" disabled={busy} onClick={()=>void finish()}>{t("确认解绑", "Confirm unlink")}</button>}
    </DialogActions>
  </Modal>;
}
export function SignOutDialog({t,close,signOut}:{t:T;close:()=>void;signOut:()=>Promise<boolean>}) {
  const {busy,run,error}=useAction(t);
  return <Modal title={t("退出登录？","Sign Out?")} close={close} closeLabel={t("关闭","Close")} dismissible={!busy}>
    <p>{t("你可以随时重新登录。","You can sign back in at any time.")}</p>
    <ErrorLine error={error}/>
    <DialogActions>
      <button className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
      <button className="primary" disabled={busy} onClick={()=>void run(async()=>{if(await signOut())close();})}>{t("退出登录","Sign Out")}</button>
    </DialogActions>
  </Modal>;
}
function DeletionDialog({profile,t,request,close,deleted}:{profile:AccountProfile;t:T;request:AccountRequest;close:()=>void;deleted:()=>Promise<void>}) {
  const [identifier,setIdentifier]=useState(""),[phrase,setPhrase]=useState(""),[code,setCode]=useState(""),[receipt,setReceipt]=useState<CodeReceipt>();
  const [composing,setComposing]=useState(false);
  const [session]=useState(()=>({generation:authGeneration(),identity:authIdentity()}));
  const current=()=>session.generation===authGeneration() && session.identity===authIdentity();
  const {busy,error,run}=useAction(t),[remaining,cooldown]=useCooldown();
  const required=t(confirmation,"I confirm account deletion");
  const valid=!busy && !composing && phrase===required && ((profile.email_verified&&identifier===profile.email)||(profile.phone_verified&&identifier===profile.phone));
  const ready=valid && !!receipt && sixDigits(code);
  // The identity API requires the same confirmation value in every locale.
  const payload={identifier,confirmation};
  function sendCode() {
    if(!valid || remaining || !current())return;
    void run(async()=>{
      setReceipt(await request<CodeReceipt>("/api/me/deletion/verification-codes","POST",payload));
      cooldown();
    },e=>{if(e instanceof AuthRequestError&&e.status===429)cooldown(e.retryAfter||60);});
  }
  function submit() {
    if(!ready || !current())return;
    void run(async()=>{
      await request("/api/me/deletion","POST",{...payload,verification_code:code});
      if(current())await deleted();
    });
  }
  return <Modal className="account-deletion" title={t("注销账号","Delete Account")} close={close} closeLabel={t("关闭","Close")} dismissible={!busy}>
    <p><strong>{t("注销后，你的账号和云端数据（包括历史消息、任务、技能、远程 MCP 及云端文件等）将永久清除，无法恢复。","Your account and all cloud data will be permanently deleted. This includes your message history, tasks, skills, remote MCP servers, and files stored in the cloud. This can’t be undone.")}</strong>
      {t("你电脑上的本地项目文件不受影响。"," Local project files on your computer won’t be affected.")}</p>
    <p>{t("所有设备上的登录会话和个人访问令牌都将失效。","All sessions on all devices and all personal access tokens will be revoked.")}</p>
    <Field label={t("已验证邮箱或手机号","Verified email or phone")}><input disabled={busy} autoComplete="username" value={identifier} onChange={e=>{setIdentifier(e.target.value);setReceipt(undefined);setCode("");}}/></Field>
    <Field label={t(`输入「${required}」`,`Type “${required}”`)}>
      <input value={phrase} disabled={busy} autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false}
        onCompositionStart={()=>setComposing(true)} onCompositionEnd={()=>setComposing(false)} onChange={e=>setPhrase(e.target.value)}/>
    </Field>
    <button className="secondary" disabled={!valid||remaining>0} onClick={sendCode}>{remaining?t(`${remaining} 秒后重发`,`Resend in ${remaining}s`):t("发送验证码","Send code")}</button>
    {receipt&&<CodeField code={code} setCode={setCode} t={t} disabled={busy}/>}<ErrorLine error={error}/>
    <DialogActions>
      <button className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button>
      <button type="button" className="danger" disabled={!ready} onKeyDown={e=>{if(e.key==="Enter")e.preventDefault();}} onClick={submit}>{t("确认注销","Confirm Deletion")}</button>
    </DialogActions>
  </Modal>;
}
function CreateTokenDialog({t,close,create}:{t:T;close:()=>void;create:(name:string,days:number)=>Promise<void>}) {
  const {show} = useToast();
  const [name,setName]=useState(""),[days,setDays]=useState(90),{busy,run}=useAction(t, text => show(text, {tone:"error"}));
  const valid=!!name.trim()&&new TextEncoder().encode(name.trim()).length<=100;
  return <Modal title={t("创建个人访问令牌","Create personal access token")} close={close} closeLabel={t("关闭","Close")} dismissible={!busy} onSubmit={e=>{e.preventDefault();if(valid)void run(()=>create(name.trim(),days));}}>
    <Field label={t("名称","Name")}><input required value={name} onChange={e=>setName(e.target.value)}/></Field>
    <Field label={t("有效期","Expiration")}><select value={days} onChange={e=>setDays(Number(e.target.value))}>{[[30,t("30 天","30 days")],[90,t("90 天","90 days")],[180,t("180 天","180 days")],[365,t("1 年","1 year")],[0,t("长期有效","Never")]].map(([value,label])=><option key={value} value={value}>{label}</option>)}</select></Field>
    {!valid&&name.trim()&&<p className="danger-text small">{t("名称不能超过 100 字节。","Name must be at most 100 bytes.")}</p>}
    <DialogActions><button type="button" className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button><button className="primary" disabled={busy||!valid}>{t("创建","Create")}</button></DialogActions>
  </Modal>;
}
function ConfirmRevoke({t,token,close,revoke}:{t:T;token:PersonalToken;close:()=>void;revoke:()=>Promise<void>}) {
  const {show} = useToast();
  const {busy,run}=useAction(t, text => show(text, {tone:"error"}));
  return <Modal title={t("撤销令牌","Revoke token")} close={close} closeLabel={t("关闭","Close")} dismissible={!busy}><p>{t("撤销后，使用此令牌的应用将无法继续访问。","Apps using this token will no longer have access.")} <strong>{token.name}</strong></p><DialogActions><button className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button><button className="danger" disabled={busy} onClick={()=>void run(revoke)}>{t("确认撤销","Revoke")}</button></DialogActions></Modal>;
}
function ReauthDialog({t,request,receipt,close,replay}:{t:T;request:AccountRequest;receipt:CodeReceipt;close:()=>void;replay:()=>Promise<void>}) {
  const [code,setCode]=useState(""),[target,setTarget]=useState(receipt.identifier),[verified,setVerified]=useState(false),[remaining,cooldown]=useCooldown(),{busy,error,run}=useAction(t);
  useEffect(()=>{cooldown(receipt.retry_after||60);},[]);
  return <Modal title={t("验证身份","Verify your identity")} close={close} closeLabel={t("关闭","Close")} dismissible={!busy}><p>{t("验证码已发送至","Code sent to")} {target}</p><CodeField code={code} setCode={setCode} t={t}/><button className="text-button" disabled={busy||remaining>0} onClick={()=>void run(async()=>{const r=await request<CodeReceipt>("/api/reauth/verification-codes","POST",{});setTarget(r.identifier);setCode("");setVerified(false);cooldown(r.retry_after||60);},e=>{if(e instanceof AuthRequestError&&e.status===429)cooldown(e.retryAfter||60);})}>{remaining?t(`${remaining} 秒后重发`,`Resend in ${remaining}s`):t("重新发送","Resend")}</button><ErrorLine error={error}/><DialogActions><button className="secondary ghost" disabled={busy} onClick={close}>{t("取消","Cancel")}</button><button className="primary" disabled={busy||(!verified&&!sixDigits(code))} onClick={()=>void run(async()=>{if(!verified){await request("/api/reauth","POST",{verification_code:code});setVerified(true);}try{await replay();}catch(e){if(!needsReauthentication(e))throw e;setVerified(false);const r=await request<CodeReceipt>("/api/reauth/verification-codes","POST",{});setTarget(r.identifier);setCode("");cooldown(r.retry_after||60);}})}>{t("验证并继续","Verify and continue")}</button></DialogActions></Modal>;
}
