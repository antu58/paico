import { useToast } from "./Toast";
import { useEffect, useRef, useState } from "react";
import { Popover } from "./overlays";
import { Camera, Loader2, ImagePlus, RotateCcw } from "lucide-react";
import type { Lang } from "../preferences";
import type { UserProfile } from "../api/models";
import {
  loadUserAvatar,
  peekUserAvatarUrl,
  reconcileUserAvatarCache,
  USER_AVATAR_ACCEPT,
  UserAvatarError,
  userAvatarErrorMessage,
  validUserAvatarId,
  validUserAvatarSha256,
  type UserAvatarFetcher,
} from "../api/userAvatar";

export function useUserAvatar(
  userId?: string | null,
  profile?: UserProfile | null,
  fetcher?: UserAvatarFetcher,
): string | null {
  const validUid = validUserAvatarId(userId) ? userId : null;
  const sha =
    validUid &&
    profile &&
    (!profile.user_id || profile.user_id === validUid) &&
    validUserAvatarSha256(profile.avatar_sha256)
      ? profile.avatar_sha256
      : null;
  const key = validUid && sha ? validUid + ":" + sha : "";
  const [resolved, setResolved] = useState<{ key: string; url: string } | null>(() => {
    const cached = key ? peekUserAvatarUrl(validUid, sha) : null;
    return cached ? { key, url: cached } : null;
  });

  useEffect(() => {
    if (!validUid) {
      setResolved(null);
      return;
    }
    void reconcileUserAvatarCache(validUid, sha);
    if (!sha || !fetcher) {
      setResolved(null);
      return;
    }
    const immediate = peekUserAvatarUrl(validUid, sha);
    if (immediate) {
      setResolved({ key, url: immediate });
      return;
    }
    const controller = new AbortController();
    let active = true;
    void loadUserAvatar(validUid, sha, fetcher, controller.signal)
      .then(url => {
        if (active) setResolved({ key, url });
      })
      .catch(() => {
        if (active) setResolved(current => (current?.key === key ? null : current));
      });
    return () => {
      active = false;
      controller.abort();
    };
  }, [validUid, sha, key, fetcher]);

  if (!key) return null;
  return resolved?.key === key ? resolved.url : peekUserAvatarUrl(validUid, sha);
}

export function UserAvatar({
  avatarUrl,
  fallback,
  className = "",
  alt = "",
}: {
  avatarUrl?: string | null;
  fallback: string;
  className?: string;
  alt?: string;
}) {
  const [brokenUrl, setBrokenUrl] = useState<string | null>(null);
  const src = avatarUrl && avatarUrl !== brokenUrl ? avatarUrl : null;
  return (
    <span className={("user-avatar " + (src ? "has-image " : "") + className).trim()}>
      {src ? (
        <img
          className="user-avatar-img"
          src={src}
          alt={alt}
          draggable={false}
          onError={() => setBrokenUrl(src)}
        />
      ) : (
        fallback
      )}
    </span>
  );
}

export function UserAvatarEditor({
  lang,
  name,
  profile,
  avatarUrl,
  offline = false,
  onUpload,
  onDelete,
}: {
  lang: Lang;
  name: string;
  profile?: UserProfile | null;
  avatarUrl?: string | null;
  offline?: boolean;
  onUpload: (file: File) => Promise<void>;
  onDelete: () => Promise<void>;
}) {
  const t = (zh: string, en: string) => (lang === "zh" ? zh : en);
  const inputRef = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState<"upload" | "delete" | null>(null);
  const {show} = useToast();
  const [validation, setValidation] = useState("");
  const hasCustomAvatar = Boolean(profile?.avatar_sha256);
  const fallback = (name || "").trim().slice(0, 1) || t("我", "M");
  const disabled = Boolean(busy) || offline;

  async function handleFileChange(event: React.ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file || busy || offline) return;
    setValidation("");
    setBusy("upload");
    try {
      await onUpload(file);
    } catch (err) {
      const message = userAvatarErrorMessage(err, lang);
      if (err instanceof UserAvatarError && ["invalid_type", "file_too_large", "decode_failed"].includes(err.code)) {
        setValidation(message);
      } else show(message, {tone:"error"});
    } finally {
      setBusy(null);
    }
  }

  async function handleReset() {
    if (busy || offline || !hasCustomAvatar) return;
    setValidation("");
    setBusy("delete");
    try {
      await onDelete();
    } catch (err) {
      show(userAvatarErrorMessage(err, lang), {tone:"error"});
    } finally {
      setBusy(null);
    }
  }

  const pickFile = () => {
    if (disabled) return;
    inputRef.current?.click();
  };

  const anchor = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const label = t("头像", "Avatar");
  return <div className="profile-avatar">
    <input ref={inputRef} type="file" accept={USER_AVATAR_ACCEPT} className="user-avatar-file-input"
      aria-label={t("选择头像图片", "Choose avatar image")} tabIndex={-1} onChange={e=>void handleFileChange(e)}/>
    <button type="button" ref={anchor} className={busy ? "user-avatar-trigger is-busy" : "user-avatar-trigger"} aria-expanded={open} disabled={disabled}
      aria-label={busy ? (busy==="upload" ? t("上传中…","Uploading…") : t("恢复中…","Resetting…")) : label}
      onClick={()=>setOpen(!open)}>
      <UserAvatar avatarUrl={avatarUrl} fallback={fallback} />
      <span className="user-avatar-trigger-badge" aria-hidden="true">
        {busy ? <Loader2 size={12} className="user-avatar-spinner"/> : <Camera size={11}/>}
      </span>
    </button>
    {open && <Popover placement="below-start" anchor={anchor} close={()=>setOpen(false)} label={label} className="profile-avatar-menu">
      <button type="button" onClick={()=>{setOpen(false);pickFile();}}><ImagePlus size={16}/>{t("更换头像","Change avatar")}</button>
      {hasCustomAvatar && <button type="button" className="user-avatar-reset" onClick={()=>{setOpen(false);void handleReset();}}>
        <RotateCcw size={16}/>{t("恢复默认头像","Reset to default")}
      </button>}
    </Popover>}
    {validation && <p className="danger-text small user-avatar-error" role="alert">{validation}</p>}
  </div>;
}
