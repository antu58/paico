import { Plus, Upload, Pencil } from "lucide-react";
import { Modal } from "../components/overlays";
import { Button, Switch, Field, Refresh, PageHeader, ResponsiveTable, Status, PaginatedList, ConfirmDialog } from "./ui";
import type { PanelProps } from "./api";
import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { t, ADMIN_SKILLS, commaList, resourcePath, writeJSON } from "./api";

type Scope = "bot" | "worker" | "both";
const scopeLabels: Record<Scope, string> = { bot: t("仅派派", "Pai only"), worker: t("仅 Worker", "Worker only"), both: t("派派和 Worker", "Pai and Worker") };
const sourceLabels: Record<string, string> = { builtin_seed: t("内置种子", "Built-in"), builtin: t("内置种子", "Built-in"), manual: t("手动", "Manual"), upload: t("上传", "Upload"), external: t("外部链接", "Link") };
const slugPattern = /^[a-z0-9][a-z0-9_-]{0,95}$/;

interface Reference { path: string; size?: number; hash?: string }
interface SkillFile { path: string; content?: string; content_base64?: string; delete?: boolean }
interface Skill {
  id: string; slug: string; name: string; description: string; scope: Scope;
  tags?: string[]; sort_order: number; enabled: boolean;
  source_type: string; source_ref?: string; content: string; references?: Reference[];
  reference_count?: number; files?: SkillFile[];
}
interface DraftFile { key: number; path: string; originalPath?: string; content: string; binary?: boolean; changed: boolean }
interface SkillForm {
  id: string; slug: string; name: string; description: string; scope: Scope; tags: string;
  sort_order: string; enabled: boolean; content: string;
  files: DraftFile[]; originalPaths: string[];
}
interface ImportForm { tab: "local" | "external"; file: File | null; source_ref: string; slug: string; name: string; description: string; scope: Scope }

const newSkill = (): SkillForm => ({ id: "", slug: "", name: "", description: "", scope: "both", tags: "", sort_order: "100", enabled: true, content: "", files: [], originalPaths: [] });
const newImport = (): ImportForm => ({ tab: "local", file: null, source_ref: "", slug: "", name: "", description: "", scope: "both" });
let fileKey = 0;

function validReferencePath(path: string) {
  return path.length > 0 && path.length <= 512 && !/[\\:\x00\r\n]/.test(path) && path.toLowerCase() !== "skill.md" && path.split("/").every(part => part.length > 0 && part.length <= 255 && !part.startsWith("."));
}
function validPaths(files: DraftFile[]) {
  const names = files.map(file => file.path.trim().toLowerCase());
  return files.length <= 128 && files.every(file => validReferencePath(file.path.trim())) && names.every((name, index) => names.every((other, otherIndex) => index === otherIndex || (name !== other && !name.startsWith(`${other}/`) && !other.startsWith(`${name}/`))));
}
function publicHTTPS(value: string) {
  try { const url = new URL(value.trim()); return url.protocol === "https:" && Boolean(url.hostname) && !url.username && !url.password && !url.hash && (!url.port || url.port === "443"); }
  catch { return false; }
}
function validLocalUpload(file: File | null) {
  return !!file && file.size > 0 && (/\.md$/i.test(file.name) ? file.size <= 1024 * 1024 : /\.zip$/i.test(file.name) && file.size <= 12 * 1024 * 1024);
}
function sourceText(source: string) { return sourceLabels[source] || "—"; }

function scopeSelect(value: Scope, change: (value: Scope) => void) {
  return <select value={value} onChange={event => change(event.target.value as Scope)}>
    <option value="both">{scopeLabels.both}</option><option value="bot">{scopeLabels.bot}</option><option value="worker">{scopeLabels.worker}</option>
  </select>;
}

function skillDraft(skill: Skill): SkillForm {
  const references = skill.references || [];
  const provided = new Map((skill.files || []).map(file => [file.path, file]));
  const originalPaths = [...new Set([...references.map(file => file.path), ...provided.keys()])];
  return { id: skill.id, slug: skill.slug, name: skill.name, description: skill.description || "", scope: skill.scope, tags: (skill.tags || []).join(", "), sort_order: String(skill.sort_order ?? 100), enabled: skill.enabled, content: skill.content || "", originalPaths,
    files: originalPaths.map(path => ({ key: ++fileKey, path, originalPath: path, content: provided.get(path)?.content ?? "", binary: provided.get(path)?.content === undefined, changed: false })) };
}

// PATCH uses a reference-file delta. Unedited binary or textual attachments
// must remain intact; removed/renamed paths are explicitly deleted.
function skillFilesPayload(form: SkillForm): SkillFile[] {
  const names = new Set(form.files.map(file => file.path.trim()));
  return [
    ...form.originalPaths.filter(path => !names.has(path)).map(path => ({ path, delete: true })),
    ...form.files.filter(file => !file.originalPath || file.changed || file.originalPath !== file.path.trim()).map(file => ({ path: file.path.trim(), content: file.content }))
  ];
}

function fileCount(skill: Skill) {
  const count = skill.reference_count ?? skill.references?.length ?? skill.files?.length ?? 0;
  return count + " " + t("个参考文件", count === 1 ? "file" : "files");
}

export function SkiffRecommendedSkillsPanel({ client, notify, onError }: PanelProps) {
  const [skills, setSkills] = useState<Skill[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [form, setForm] = useState<SkillForm | null>(null);
  const [filesTab, setFilesTab] = useState(false);
  const pathInput = useRef<HTMLInputElement>(null);
  const [expandedFile, setExpandedFile] = useState<number | null>(null);
  useEffect(() => {
    const input = pathInput.current;
    if (!filesTab || !input || expandedFile === null) return;
    input.focus({preventScroll:true});
    input.setSelectionRange(input.value.length, input.value.length);
    input.closest(".ops-file-editor")?.scrollIntoView?.({
      block: "nearest", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "instant" : "smooth"
    });
  }, [expandedFile, filesTab]);
  const [importForm, setImportForm] = useState<ImportForm | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const [deleteTarget, setDeleteTarget] = useState<Skill | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const payload = await client.request<Skill[] | { skills: Skill[] }>(ADMIN_SKILLS);
      setSkills(Array.isArray(payload) ? payload : payload.skills || []);
    } catch (error) { onError(error); }
    finally { setLoading(false); }
  }, [client, onError]);
  useEffect(() => { void load(); }, [load]);

  function change<K extends keyof SkillForm>(key: K, value: SkillForm[K]) {
    setForm(current => current ? { ...current, [key]: value } : current);
  }
  function changeImport<K extends keyof ImportForm>(key: K, value: ImportForm[K]) {
    setImportForm(current => current ? { ...current, [key]: value } : current);
  }
  function changeFile(key: number, patch: Partial<DraftFile>) {
    setForm(current => current ? { ...current, files: current.files.map(file => file.key === key ? { ...file, ...patch } : file) } : current);
  }

  async function edit(skill: Skill) {
    if (busy) return;
    setBusy(true);
    try {
      const detail = await client.request<Skill>(resourcePath(ADMIN_SKILLS, skill.id));
      setFilesTab(false);
      setExpandedFile(null);
      setForm(skillDraft({ ...skill, ...detail }));
    } catch (error) { onError(error); }
    finally { setBusy(false); }
  }

  async function mutate(action: () => Promise<unknown>, close?: () => void, message = t("已保存", "Saved")) {
    if (busy) return;
    setBusy(true);
    try { await action(); close?.(); await load(); notify(message); }
    catch (error) { onError(error); }
    finally { setBusy(false); }
  }

  const formValid = form && slugPattern.test(form.slug.trim()) && form.name.trim() && form.content.trim() && /^-?\d+$/.test(form.sort_order) && Number.isSafeInteger(Number(form.sort_order)) && validPaths(form.files);
  async function save(event: FormEvent) {
    event.preventDefault();
    if (!form || !formValid) return;
    const { id, slug, name, description, scope, tags, sort_order, enabled, content } = form;
    // Omit legacy recommended_roles so edits preserve any existing values.
    await mutate(() => writeJSON(client, ADMIN_SKILLS, id, {
      ...(id ? {} : { slug: slug.trim() }), name: name.trim(), description, scope, tags: commaList(tags),
      sort_order: Number(sort_order), enabled, content,
      files: skillFilesPayload(form)
    }), () => setForm(null));
  }

  const importValid = importForm && (!importForm.slug.trim() || slugPattern.test(importForm.slug.trim())) && (importForm.tab === "local" ? validLocalUpload(importForm.file) : publicHTTPS(importForm.source_ref) && Boolean(importForm.slug.trim()));
  async function importSkill(event: FormEvent) {
    event.preventDefault();
    if (!importForm || !importValid) return;
    const { tab, file, source_ref, slug, name, description, scope } = importForm;
    const metadata = { ...(slug.trim() ? { slug: slug.trim() } : {}), ...(name.trim() ? { name: name.trim() } : {}), ...(description.trim() ? { description: description.trim() } : {}), scope };
    await mutate(() => {
      if (tab === "external") return writeJSON(client, `${ADMIN_SKILLS}/import`, "", { ...metadata, source_ref: source_ref.trim() });
      const data = new FormData();
      data.append("file", file!);
      for (const [key, value] of Object.entries(metadata)) data.append(key, value);
      return client.request(`${ADMIN_SKILLS}/import`, {method: "POST", body: data});
    }, () => setImportForm(null), t("已导入", "Imported"));
  }

  return <>
    <PaginatedList items={skills} loading={loading} label={t("推荐技能列表", "Recommended skills")} emptyText={t("暂无推荐技能", "No recommended skills")} header={<PageHeader title={t("推荐技能", "Recommended skills")} loading={loading} actions={<>
      <Refresh onClick={() => void load()} disabled={loading || busy || Boolean(form || importForm || deleteTarget)} />
      <Button icon={<Upload />} onClick={() => { if (!busy) setImportForm(newImport()); }}>{t("上传 / 导入", "Import")}</Button>
      <Button appearance="primary" icon={<Plus />} onClick={() => { if (!busy) { setFilesTab(false); setExpandedFile(null); setForm(newSkill()); } }}>{t("新建推荐技能", "New skill")}</Button>
    </>} />}>
      {rows => <ResponsiveTable headers={[t("技能", "Skill"), t("描述", "Description"), t("适用范围", "Scope"), t("附属文件", "Files"), t("来源", "Source"), t("排序", "Order"), t("状态", "Status"), t("操作", "Actions")]}>
        {rows.map(skill => <tr key={skill.id}>
          <td data-label={t("技能", "Skill")}><div className="primary-cell"><span className="ops-strong">{skill.name}</span><span className="user-contact">{skill.slug}</span></div></td>
          <td data-label={t("描述", "Description")}><span title={skill.description}>{(skill.description || "").length > 80 ? `${skill.description.slice(0, 80)}…` : skill.description || "—"}</span></td>
          <td data-label={t("适用范围", "Scope")}>{scopeLabels[skill.scope] || "—"}</td>
          <td data-label={t("附属文件", "Files")}>{fileCount(skill)}</td>
          <td data-label={t("来源", "Source")}>{sourceText(skill.source_type)}</td>
          <td data-label={t("排序", "Order")}>{skill.sort_order}</td>
          <td data-label={t("状态", "Status")}><Status active={skill.enabled}>{skill.enabled ? t("已启用", "Enabled") : t("已停用", "Disabled")}</Status></td>
          <td data-label={t("操作", "Actions")} className="action-cell"><Switch aria-label={`${t("启用", "Enable")} ${skill.name}`} checked={skill.enabled} disabled={busy} onChange={enabled => void mutate(() => writeJSON(client, ADMIN_SKILLS, skill.id, { enabled }), undefined, enabled ? t("已启用", "Enabled") : t("已停用", "Disabled"))} /><Button appearance="quiet" icon={<Pencil />} disabled={busy} onClick={() => void edit(skill)}>{t("编辑", "Edit")}</Button><Button appearance="quiet" className="danger-text" disabled={busy} onClick={() => setDeleteTarget(skill)}>{t("删除", "Delete")}</Button></td>
        </tr>)}
      </ResponsiveTable>}
    </PaginatedList>

    {form && <Modal closeLabel={t("关闭", "Close")} className="ops-modal ops-wide ops-skill-editor" dismissible={!busy} title={form?.id ? t("编辑推荐技能", "Edit skill") : t("新建推荐技能", "New skill")} close={() => !busy && setForm(null)} onSubmit={save} footer={<div className="actions"><Button type="button" disabled={busy} onClick={() => setForm(null)}>{t("取消", "Cancel")}</Button><Button appearance="primary" type="submit" disabled={busy || !formValid}>{busy ? t("保存中...", "Saving…") : t("保存", "Save")}</Button></div>}>
      <div className="task-filters" role="group" aria-label={t("编辑区域", "Editing section")}>
        <button type="button" aria-pressed={!filesTab} onClick={() => setFilesTab(false)}>{t("基础与正文", "Skill & content")}</button>
        <button type="button" aria-pressed={filesTab} onClick={() => setFilesTab(true)}>{t("附属文件", "Files")} · {form.files.length}</button>
      </div>
      {!filesTab ? <div className="dialog-form form-grid ops-skill-scroll">
        <Field label={t("名称", "Name")} required><input value={form.name} onChange={({target: data}) => change("name", data.value)} /></Field>
        <Field label="Slug" required><input value={form.slug} readOnly={Boolean(form.id)} placeholder="skill-name" onChange={({target: data}) => change("slug", data.value)} /></Field>
        <Field className="form-wide" label={t("描述", "Description")}><textarea value={form.description} onChange={({target: data}) => change("description", data.value)} /></Field>
        <Field label={t("适用范围", "Scope")}>{scopeSelect(form.scope, value => change("scope", value))}</Field>
        <Field label={t("排序值", "Sort order")}><input type="number" value={form.sort_order} onChange={({target: data}) => change("sort_order", data.value)} /></Field>
        <Field className="form-wide" label={t("标签", "Tags")} hint={t("用逗号分隔，支持中英文逗号", "Separate tags with commas")}><input value={form.tags} onChange={({target: data}) => change("tags", data.value)} /></Field>
        <Switch className="form-wide" checked={form.enabled} label={t("启用推荐技能", "Enable recommendation")} onChange={enabled => change("enabled", enabled)} />
        <Field className="form-wide" label={t("Markdown 正文", "Markdown")} required><textarea className="code-textarea" value={form.content} onChange={({target: data}) => change("content", data.value)} /></Field>
      </div> : <div className="ops-skill-scroll dialog-form">
          <div className="dialog-toolbar"><span className="ops-strong">{t("附属参考文件", "Reference files")}</span><Button type="button" icon={<Plus />} disabled={form.files.length >= 128} onClick={() => {
            const key = ++fileKey;
            change("files", [...form.files, { key, path: "references/", content: "", changed: true }]);
            setExpandedFile(key);
          }}>{t("新增文件", "Add file")}</Button></div>
          {form.files.map((file, index) => <div key={file.key} className="dialog-form ops-file-editor">
            <div className="entity-row"><div><span className="ops-strong" title={file.path}>{file.path || `${t("文件", "File")} ${index + 1}`}</span></div><div><Button type="button" appearance="quiet" aria-label={`${t("编辑文件", "Edit file")} ${file.path}`} aria-expanded={expandedFile === file.key} onClick={() => setExpandedFile(expandedFile === file.key ? null : file.key)}>{expandedFile === file.key ? t("收起", "Collapse") : t("编辑", "Edit")}</Button><Button type="button" appearance="quiet" className="danger-text" aria-label={`${t("删除文件", "Remove file")} ${file.path}`} onClick={() => change("files", form.files.filter(item => item.key !== file.key))}>{t("删除", "Delete")}</Button></div></div>
            {expandedFile === file.key ? <>
              <Field label={t("相对路径", "Relative path")} required><input ref={pathInput} value={file.path} readOnly={file.binary && !file.changed} placeholder="references/guide.md" onChange={({target: data}) => changeFile(file.key, { path: data.value })} /></Field>
              {file.binary && !file.changed ? <Button type="button" onClick={() => changeFile(file.key, { changed: true, binary: false, content: "" })}>{t("替换文件内容", "Replace contents")}</Button> : <Field label={t("文件内容", "File contents")}><textarea className="code-textarea" value={file.content} onChange={({target: data}) => changeFile(file.key, { content: data.value, changed: true })} /></Field>}
            </> : null}
          </div>)}
          {!form.files.length && <p className="section-empty">{t("暂无附属文件", "No files yet")}</p>}
      </div>}
    </Modal>}

    {importForm && <Modal closeLabel={t("关闭", "Close")} className="ops-modal" title={t("上传 / 导入", "Import")} close={() => !busy && setImportForm(null)}
      onSubmit={importSkill} footer={<>
        <Button type="button" disabled={busy} onClick={() => setImportForm(null)}>{t("取消", "Cancel")}</Button>
        <Button appearance="primary" type="submit" disabled={busy || !importValid}>{busy ? t("导入中...", "Importing…") : t("导入", "Import")}</Button>
      </>}>
      <div className="dialog-form">
        <div className="ops-import-mode">{(["local", "external"] as const).map(tab => <Button key={tab} aria-pressed={importForm.tab === tab} onClick={() => setImportForm({...importForm, tab, file: null})}>{tab === "local" ? t("本地上传", "Upload") : t("外部链接导入", "From URL")}</Button>)}</div>
        {importForm.tab === "local" ? <Field label={t("技能文件", "Skill file")} required validationMessage={importForm.file && !validLocalUpload(importForm.file) ? t("请选择不超过 1 MB 的 .md 或 12 MB 的 .zip 文件。", "Select a .md up to 1 MB or a .zip up to 12 MB.") : undefined}><div><input ref={fileInput} type="file" accept=".md,.zip" className="visually-hidden" tabIndex={-1} onChange={event => changeImport("file", event.target.files?.[0] || null)} /><Button type="button" icon={<Upload />} onClick={() => fileInput.current?.click()}>{t("选择文件", "Choose file")}</Button>{" "}<span title={importForm.file?.name}>{importForm.file ? (importForm.file.name.length > 50 ? `${importForm.file.name.slice(0, 50)}…` : importForm.file.name) : t("未选择文件", "No file selected")}</span></div></Field> : <Field label={t("公开 HTTPS 链接", "Public HTTPS URL")} required><input type="url" value={importForm.source_ref} placeholder="https://example.com/SKILL.md" onChange={({target: data}) => changeImport("source_ref", data.value)} /></Field>}
        <Field label="Slug" required={importForm.tab === "external"} hint={importForm.tab === "local" ? t("留空使用文件名", "Leave blank to use the filename") : undefined}><input value={importForm.slug} onChange={({target: data}) => changeImport("slug", data.value)} /></Field>
        <Field label={t("名称（可选）", "Name (optional)")}><input value={importForm.name} onChange={({target: data}) => changeImport("name", data.value)} /></Field>
        <Field label={t("描述（可选）", "Description (optional)")}><textarea value={importForm.description} onChange={({target: data}) => changeImport("description", data.value)} /></Field>
        <Field label={t("适用范围", "Scope")}>{scopeSelect(importForm.scope, value => changeImport("scope", value))}</Field>
      </div>
    </Modal>}
    <ConfirmDialog open={Boolean(deleteTarget)} title={t("删除推荐技能", "Delete recommendation")} detail={t(`确认删除“${deleteTarget?.name}”？删除后将不再向用户推荐，不影响用户已复制的副本。`, `Stop recommending “${deleteTarget?.name}”? Existing copies are unaffected.`)} confirmLabel={t("删除", "Delete")} busy={busy} onCancel={() => !busy && setDeleteTarget(null)} onConfirm={() => { if (deleteTarget) void mutate(() => client.request(resourcePath(ADMIN_SKILLS, deleteTarget.id), { method: "DELETE" }), () => setDeleteTarget(null), t("已删除", "Deleted")); }} />
  </>;
}
