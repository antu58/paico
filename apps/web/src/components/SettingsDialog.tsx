import { useToast } from "./Toast";
import { useState } from "react";
import { ChevronRight, Info, Laptop, Settings2, Globe, Clock, SunMoon, FolderDown, ShieldCheck } from "lucide-react";
import { desktop } from "../desktop";
import type { Lang, LanguagePreference, Theme } from "../preferences";
import { isUploadComputer } from "../api/deviceFiles";
import { nodeDisplayName } from "../api/nodeNames";
import type { Account, Node } from "../api/models";
import { Modal } from "./ui";
import { languageLabel } from "./LanguageOptions";
import { PreventSleepSetting } from "./PreventSleepSetting";
import { ReceiveDirectorySetting } from "./ReceiveDirectorySetting";
import { UserAvatar } from "./UserAvatar";
import { formatStorage, storageTone } from "../api/cloudStorage";
import { SkillCacheSetting, useSkillCacheSetting } from "./SkillCacheSetting";
import { FolderPermissionsSetting, useFolderPermissionsSetting } from "./FolderPermissionsSetting";

export type SettingsTab = "general" | "device" | "about";
type Props = {
  lang: Lang;
  preview: boolean;
  initialTab?: SettingsTab;
  close: () => void;
  language: LanguagePreference;
  setLanguage: (value: LanguagePreference) => void;
  timezone?: string;
  defaultTimezone?: string;
  setTimezone?: (zone: string) => void;
  regionBusy?: boolean;
  theme: Theme;
  setTheme: (value: Theme) => void;
  account?: Account;
  accountName?: string;
  accountEmail?: string;
  openAccount?: () => void;
  avatarUrl?: string | null;
  engineEntry?: React.ReactNode;
  nodes?:Node[];
  uploadTarget?:string;
  setUploadTarget?:(target:string)=>Promise<boolean>;
  offline?: boolean;
};

export function ProfileHero({lang, account, accountName, accountEmail, avatarUrl, openAccount, nodes}: Props) {
  const contact = accountEmail ?? account?.email ?? "";
  const name = (accountName ?? account?.name)?.trim() || contact.split("@")[0] || account?.user_id || "";
  const cloud = nodes?.find(node => node.type === "cloud");
  const storage = cloud?.cloud_storage ?? (cloud?.storage_used_bytes != null && cloud.storage_quota_bytes ?
    {used_bytes: cloud.storage_used_bytes, quota_bytes: cloud.storage_quota_bytes} : undefined);
  const size = (bytes: number) => formatStorage(bytes).replace(".0 ", " ");
  return <div className="profile-card">
    <button className="profile-identity" onClick={openAccount} aria-label={lang === "zh" ? "账号中心" : "Account Center"}>
      <UserAvatar avatarUrl={avatarUrl} fallback={name.slice(0, 1).toUpperCase()} />
      <span className="profile-name"><strong>{name}</strong>{contact && <small>{contact}</small>}</span>
      <ChevronRight size={16} />
    </button>
    {storage && storage.quota_bytes > 0 && <div className="profile-storage">
      <span>{lang === "zh" ? "个人云空间" : "Personal Cloud Space"}</span>
      <span>{size(storage.used_bytes)} / {size(storage.quota_bytes)}</span>
      <div className={"profile-progress " + storageTone(storage.used_bytes, storage.quota_bytes)}>
        <div style={{width: Math.min(100, Math.max(0, 100 * storage.used_bytes / storage.quota_bytes)) + "%"}} />
      </div>
    </div>}
  </div>;
}

export function ProfilePreferences({lang, language, setLanguage, timezone="", defaultTimezone, setTimezone, regionBusy, theme, setTheme, nodes=[], uploadTarget="cloud", setUploadTarget, offline}: Props) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const zones = new Set(["UTC", "America/Los_Angeles", "Asia/Shanghai", ...(Intl.supportedValuesOf?.("timeZone") ?? [])]);
  if (timezone) zones.add(timezone);
  const [savingTarget,setSavingTarget]=useState(false);
  const {show} = useToast();
  const computers=nodes.filter(isUploadComputer);
  const targetLabel=t("文件默认保存位置","Default Save Location");
  async function changeTarget(target:string) {
    if(!setUploadTarget||savingTarget)return;
    setSavingTarget(true);
    try {
      if (!await setUploadTarget(target)) throw new Error();
      show(t("保存位置已更新","Save location updated"), {tone:"success"});
    } catch {
      show(t("无法更新保存位置，请重试。","Could not update the save location. Try again."), {tone:"error"});
    }
    finally {setSavingTarget(false);}
  }
  return <div className="profile-card">
    <label className="profile-item"><Globe/><strong>{t("语言", "Language")}</strong><select aria-label={t("语言", "Language")} value={language} disabled={offline||regionBusy} onChange={e=>setLanguage(e.target.value as LanguagePreference)}>{(["system", "zh", "en"] as const).map(value=><option value={value} key={value}>{languageLabel(value,lang)}</option>)}</select></label>
    {setTimezone && <label className="profile-item region-zone"><Clock/><strong>{t("时区","Time zone")}</strong>
      <select aria-label={t("时区","Time zone")} value={timezone} disabled={offline||regionBusy} onChange={e=>setTimezone(e.target.value)}>
        <option value="">{t("默认","Default")}{defaultTimezone && " · "+defaultTimezone}</option>
        {Array.from(zones,zone=><option value={zone} key={zone}>{zone.replaceAll("_"," ")}</option>)}
      </select>
    </label>}
    <label className="profile-item"><SunMoon/><strong>{t("外观", "Appearance")}</strong><select aria-label={t("外观", "Appearance")} value={theme} onChange={e=>setTheme(e.target.value as Theme)}><option value="system">{t("跟随系统", "System")}</option><option value="light">{t("浅色", "Light")}</option><option value="dark">{t("深色", "Dark")}</option></select></label>
    {setUploadTarget&&<>
      <label className="profile-item upload-target">
        <FolderDown/><strong>{targetLabel}</strong>
        <select aria-label={targetLabel} value={uploadTarget} disabled={offline||savingTarget} onChange={e=>void changeTarget(e.target.value)}>
          <option value="cloud">{t("个人云空间","Personal Cloud Space")}</option>
          {computers.map(n=><option key={n.node_id} value={n.node_id}>{nodeDisplayName(n,lang)} · {n.online?t("在线","Online"):t("离线","Offline")}</option>)}
          {uploadTarget!=="cloud"&&!computers.some(n=>n.node_id===uploadTarget)&&<option value={uploadTarget} disabled>{t("设备不可用","Device unavailable")}</option>}
        </select>
      </label>
    </>}
  </div>;
}

export function ProfileAbout({lang}: Pick<Props, "lang">) {
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const [privacy, setPrivacy] = useState(false);
  return <div className="profile-card">
    <div className="profile-item"><Info/><strong>{t("应用版本", "App version")}</strong><div className="account-row-actions"><span className="muted">{desktop?.isDesktop ? desktop.appVersion || "—" : "Web"}</span></div></div>
    <button className="profile-item settings-policy-row" onClick={()=>setPrivacy(true)}><ShieldCheck/><strong>{t("隐私政策", "Privacy Policy")}</strong><ChevronRight size={16}/></button>
    {privacy && <PrivacyPolicy lang={lang} close={()=>setPrivacy(false)}/>}
  </div>;
}

export function SettingsDialog(props: Props) {
  const {lang, preview, engineEntry, initialTab = "general", close, account} = props;
  const t = (zh: string, en: string) => lang === "zh" ? zh : en;
  const showDevice = Boolean(desktop?.isDesktop || preview);
  const [tab, setTab] = useState<SettingsTab>(initialTab === "device" && !showDevice ? "general" : initialTab);
  const skillCache = useSkillCacheSetting(preview, tab === "device", lang);
  const folderPermissions = useFolderPermissionsSetting(preview, tab === "device", lang);
  const tabs = [
    {id: "general", title: t("通用", "General"), icon: Settings2},
    ...(showDevice ? [{id: "device", title: t("本机设备", "Local Device"), icon: Laptop}] : []),
    {id: "about", title: t("关于", "About"), icon: Info},
  ];
  return <Modal className="account-center-modal settings-dialog" title={t("设置", "Settings")} close={close} closeLabel={t("关闭", "Close")}>
    <div className="account-center-layout">
      <nav className="account-center-nav" aria-label={t("设置导航", "Settings navigation")}>
        {tabs.map(({id,title,icon:Icon}) => <button key={id} className={tab===id ? "selected" : ""} aria-current={tab===id ? "page" : undefined} onClick={()=>setTab(id as SettingsTab)}><Icon size={17}/>{title}</button>)}
      </nav>
      <section className={"account-center-content settings-content" + (tab === "device" ? "" : " profile-canvas")}>
        {tab === "device" && <h3>{tabs.find(item=>item.id===tab)?.title}</h3>}
        {tab === "general" && <>
          {account && <ProfileHero {...props}/>}
          {engineEntry}
          <h3 className="profile-label">{t("偏好设置", "Preferences")}</h3>
          <ProfilePreferences {...props}/>
        </>}
        {tab === "device" && <>
          <PreventSleepSetting lang={lang} preview={preview} minimal />
          <section className="settings-block receive-directory">
            <strong>{t("文件接收目录", "Incoming files directory")}</strong>
            <ReceiveDirectorySetting lang={lang} preview={preview}/>
          </section>
          <SkillCacheSetting lang={lang} state={skillCache}/>
          <FolderPermissionsSetting lang={lang} state={folderPermissions}/>
        </>}
        {tab === "about" && <ProfileAbout lang={lang}/>}
      </section>
    </div>
  </Modal>;
}

// Mirrors the existing mobile privacy policy, with platform-specific credential storage.
function PrivacyPolicy({lang,close}:{lang:Lang;close:()=>void}) {
  const t=(zh:string,en:string)=>lang==="zh"?zh:en;
  const policy = [
    [t("适用范围","Scope"),t("本政策说明派派协作客户端如何处理你的账号、工作台和设备数据。","This policy explains how PaiCo handles your account, workspace and device data.")],
    [t("账号与身份","Account and identity"),t("登录凭据用于验证身份及保持登录。","Sign-in credentials verify your identity and keep you signed in.")],
    [t("工作台数据","Workspace data"),t("派派、项目、会话、消息、附件、技能和连接器配置由服务端保存及同步。使用模型、设备或连接器时，相关内容会按你的操作提供给相应服务。","Pais, projects, conversations, messages, attachments, skills and connector settings are stored and synchronized by the service. Relevant content is sent to models, devices and connectors according to your actions.")],
    [t("设备与权限","Devices and permissions"),t("设备登记及连接状态用于跨端协作。文件与通知权限仅在使用相关功能时请求。设备之间的文件传输通过直连完成，接收文件保存在选择的本地位置。","Device registration and connectivity enable collaboration across devices. File and notification permissions are requested when needed. Direct transfers save received files in the chosen location.")],
    [t("存储与安全","Storage and security"),t("偏好、草稿和缓存保存在设备上。服务端数据保留及备份由服务运营方管理。","Preferences, drafts and caches are stored on your device. Server retention and backups are managed by the service operator.")],
    [t("你的选择","Your choices"),t("你可以编辑或删除记录、停用连接器、管理设备及更改系统权限。退出登录清除本地登录凭据，不删除服务端账号。","You can edit or delete records, disconnect connectors, manage devices and change system permissions. Signing out clears local sign-in credentials without deleting your account.")],
    [t("联系与数据请求","Contact and data requests"),t("如需查询个人数据、申请更正或删除账号，或了解服务端数据保留与处理规则，请联系服务运营方或管理员。","To access personal data, request correction or deletion, or learn about retention and processing, contact your service operator or administrator.")],
  ];
  return <Modal title={t("隐私政策","Privacy Policy")} closeLabel={t("关闭","Close")} close={close}><div className="settings-privacy-policy">{policy.map(([heading,body])=><section key={heading}><strong>{heading}</strong><p>{body}</p></section>)}</div></Modal>;
}
