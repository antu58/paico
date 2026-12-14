import { useToast } from "./Toast";
import { useEffect, useRef, useState } from "react";
import { Camera, Loader2 } from "lucide-react";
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
  email,
  profile,
  avatarUrl,
  offline = false,
  variant = "card",
  onUpload,
  onDelete,
}: {
  lang: Lang;
  name: string;
  email?: string;
  profile?: UserProfile | null;
  avatarUrl?: string | null;
  offline?: boolean;
  variant?: "card" | "row";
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

  const avatarTrigger = (
    <button
      type="button"
      className={"user-avatar-trigger" + (busy ? " is-busy" : "")}
      aria-label={t("更换头像", "Change avatar")}
      title={t("更换头像", "Change avatar")}
      disabled={disabled}
      onClick={pickFile}
    >
      <UserAvatar avatarUrl={avatarUrl} fallback={fallback} className="xl" />
      <span className="user-avatar-trigger-badge" aria-hidden="true">
        {busy ? <Loader2 size={14} className="user-avatar-spinner" /> : <Camera size={13} />}
      </span>
    </button>
  );

  const actions = (
    <div className="user-avatar-actions">
      <button
        type="button"
        className="secondary"
        disabled={disabled}
        onClick={pickFile}
      >
        {busy === "upload" ? t("上传中…", "Uploading…") : t("更换头像", "Change avatar")}
      </button>
      {hasCustomAvatar && (
        <button
          type="button"
          className="text-button user-avatar-reset"
          disabled={disabled}
          onClick={() => void handleReset()}
        >
          {busy === "delete" ? t("恢复中…", "Resetting…") : t("恢复默认", "Reset to default")}
        </button>
      )}
    </div>
  );

  return (
    <div className={variant === "card" ? "settings-profile-card" : "account-detail-row account-avatar-row"}>
      <input
        ref={inputRef}
        type="file"
        accept={USER_AVATAR_ACCEPT}
        className="user-avatar-file-input"
        aria-label={t("选择头像图片", "Choose avatar image")}
        tabIndex={-1}
        onChange={e => void handleFileChange(e)}
      />
      {variant === "card" ? (
        <>
          <div className="settings-profile-main">
            {avatarTrigger}
            <div className="settings-profile-meta">
              <strong>{name}</strong>
              {email && <small>{email}</small>}
              {actions}
            </div>
          </div>
        </>
      ) : (
        <div className="account-avatar-row-inner">
          <div className="account-avatar-row-main">
            <div>
              <strong>{t("头像", "Avatar")}</strong>
            </div>
            <div className="account-avatar-controls">
              {avatarTrigger}
              {actions}
            </div>
          </div>
        </div>
      )}
      {validation && <p className="danger-text small user-avatar-error" role="alert">{validation}</p>}
    </div>
  );
}
