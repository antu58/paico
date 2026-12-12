import { Button, DialogActions, Field, Input, Select, Switch, Tab, TabList, Text, Textarea } from "@fluentui/react-components";
import { Add20Regular, ArrowSync20Regular, ArrowUpload20Regular, Edit20Regular } from "@fluentui/react-icons";
import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { PaginatedList } from "../../shared/ListView";
import { AutoRevalidate, ConfirmDialog, FormDialog, FormDrawer, HeaderAction, PageHeader, ResponsiveTable, StatusBadge } from "../identity/components";
import type { PanelProps } from "../identity/panels/common";
import { ADMIN_SKILLS, commaList, resourcePath, uploadForm, writeJSON } from "./api";

type Scope = "bot" | "worker" | "both";
const scopeLabels: Record<Scope, string> = { bot: "仅派派", worker: "仅 Worker", both: "派派和 Worker" };
const sourceLabels: Record<string, string> = { builtin_seed: "内置种子", builtin: "内置种子", manual: "手动", upload: "上传", external: "外部链接" };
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
  return <Select value={value} onChange={event => change(event.target.value as Scope)}>
    <option value="both">{scopeLabels.both}</option><option value="bot">{scopeLabels.bot}</option><option value="worker">{scopeLabels.worker}</option>
  </Select>;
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

export function SkiffRecommendedSkillsPanel({ client, notify, onError }: PanelProps) {
  const [skills, setSkills] = useState<Skill[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [form, setForm] = useState<SkillForm | null>(null);
  const [expandedFile, setExpandedFile] = useState<number | null>(null);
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
      setExpandedFile(null);
      setForm(skillDraft({ ...skill, ...detail }));
    } catch (error) { onError(error); }
    finally { setBusy(false); }
  }

  async function mutate(action: () => Promise<unknown>, close?: () => void, message = "已保存") {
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
      return uploadForm(client, `${ADMIN_SKILLS}/import`, data);
    }, () => setImportForm(null), "已导入");
  }

  return <>
    <PaginatedList items={skills} loading={loading} label="推荐技能列表" emptyText="暂无推荐技能" header={<PageHeader title="推荐技能" loading={loading} actions={<>
      <AutoRevalidate onClick={() => void load()} disabled={loading || busy || Boolean(form || importForm || deleteTarget)} />
      <HeaderAction label="刷新" appearance="secondary" icon={<ArrowSync20Regular />} onClick={() => { if (!loading && !busy) void load(); }} />
      <HeaderAction label="上传 / 导入" appearance="secondary" icon={<ArrowUpload20Regular />} onClick={() => { if (!busy) setImportForm(newImport()); }} />
      <HeaderAction label="新建推荐技能" icon={<Add20Regular />} onClick={() => { if (!busy) { setExpandedFile(null); setForm(newSkill()); } }} />
    </>} />}>
      {rows => <ResponsiveTable headers={["技能", "描述", "适用范围", "附属文件", "来源", "排序", "状态", "操作"]}>
        {rows.map(skill => <tr key={skill.id}>
          <td data-label="技能"><div className="primary-cell"><Text weight="semibold">{skill.name}</Text><span className="user-contact">{skill.slug}</span></div></td>
          <td data-label="描述"><Text title={skill.description}>{(skill.description || "").length > 80 ? `${skill.description.slice(0, 80)}…` : skill.description || "—"}</Text></td>
          <td data-label="适用范围">{scopeLabels[skill.scope] || "—"}</td>
          <td data-label="附属文件">{skill.reference_count ?? skill.references?.length ?? skill.files?.length ?? 0} 个参考文件</td>
          <td data-label="来源">{sourceText(skill.source_type)}</td>
          <td data-label="排序">{skill.sort_order}</td>
          <td data-label="状态"><StatusBadge active={skill.enabled} activeText="已启用" inactiveText="已停用" /></td>
          <td data-label="操作" className="action-cell"><Switch aria-label={`启用 ${skill.name}`} checked={skill.enabled} disabled={busy} onChange={(_, data) => void mutate(() => writeJSON(client, ADMIN_SKILLS, skill.id, { enabled: data.checked }), undefined, data.checked ? "已启用" : "已停用")} /><Button appearance="subtle" icon={<Edit20Regular />} disabled={busy} onClick={() => void edit(skill)}>编辑</Button><Button appearance="subtle" className="row-delete" disabled={busy} onClick={() => setDeleteTarget(skill)}>删除</Button></td>
        </tr>)}
      </ResponsiveTable>}
    </PaginatedList>

    <FormDrawer open={Boolean(form)} title={form?.id ? "编辑推荐技能" : "新建推荐技能"} size="large" onClose={() => !busy && setForm(null)} onSubmit={save} actions={<DialogActions><Button type="button" disabled={busy} onClick={() => setForm(null)}>取消</Button><Button appearance="primary" type="submit" disabled={busy || !formValid}>{busy ? "保存中..." : "保存"}</Button></DialogActions>}>
      {form ? <div className="dialog-form form-grid">
        <Field label="名称" required><Input value={form.name} onChange={(_, data) => change("name", data.value)} /></Field>
        <Field label="Slug" required><Input value={form.slug} readOnly={Boolean(form.id)} placeholder="skill-name" onChange={(_, data) => change("slug", data.value)} /></Field>
        <Field className="form-wide" label="描述"><Textarea value={form.description} onChange={(_, data) => change("description", data.value)} /></Field>
        <Field label="适用范围">{scopeSelect(form.scope, value => change("scope", value))}</Field>
        <Field label="排序值"><Input type="number" value={form.sort_order} onChange={(_, data) => change("sort_order", data.value)} /></Field>
        <Field className="form-wide" label="标签" hint="用逗号分隔，支持中英文逗号"><Input value={form.tags} onChange={(_, data) => change("tags", data.value)} /></Field>
        <Switch className="form-wide" checked={form.enabled} label="启用推荐技能" onChange={(_, data) => change("enabled", data.checked)} />
        <Field className="form-wide" label="Markdown 正文" required><Textarea className="code-textarea" value={form.content} onChange={(_, data) => change("content", data.value)} /></Field>
        <div className="form-wide dialog-form">
          <div className="dialog-toolbar"><Text weight="semibold">附属参考文件</Text><Button type="button" appearance="secondary" icon={<Add20Regular />} disabled={form.files.length >= 128} onClick={() => {
            const key = ++fileKey;
            change("files", [...form.files, { key, path: "references/", content: "", changed: true }]);
            setExpandedFile(key);
          }}>新增文件</Button></div>
          {form.files.map((file, index) => <div key={file.key} className="dialog-form">
            <div className="entity-row"><div><Text weight="semibold" block truncate wrap={false} title={file.path}>{file.path || `文件 ${index + 1}`}</Text></div><div><Button type="button" appearance="subtle" aria-label={`编辑文件 ${file.path}`} aria-expanded={expandedFile === file.key} onClick={() => setExpandedFile(expandedFile === file.key ? null : file.key)}>{expandedFile === file.key ? "收起" : "编辑"}</Button><Button type="button" appearance="subtle" className="row-delete" aria-label={`删除文件 ${file.path}`} onClick={() => change("files", form.files.filter(item => item.key !== file.key))}>删除</Button></div></div>
            {expandedFile === file.key ? <>
              <Field label="相对路径" required><Input value={file.path} readOnly={file.binary && !file.changed} placeholder="references/guide.md" onChange={(_, data) => changeFile(file.key, { path: data.value })} /></Field>
              {file.binary && !file.changed ? <Button appearance="secondary" type="button" onClick={() => changeFile(file.key, { changed: true, binary: false, content: "" })}>替换文件内容</Button> : <Field label="文件内容"><Textarea className="code-textarea" value={file.content} onChange={(_, data) => changeFile(file.key, { content: data.value, changed: true })} /></Field>}
            </> : null}
          </div>)}
        </div>
      </div> : null}
    </FormDrawer>

    <FormDialog open={Boolean(importForm)} title="上传 / 导入" size="medium" onClose={() => !busy && setImportForm(null)}>
      {importForm ? <form className="dialog-form" onSubmit={importSkill}>
        <TabList selectedValue={importForm.tab} onTabSelect={(_, data) => setImportForm(current => current ? { ...current, tab: data.value as ImportForm["tab"], file: null } : current)} aria-label="导入方式"><Tab value="local">本地上传</Tab><Tab value="external">外部链接导入</Tab></TabList>
        {importForm.tab === "local" ? <Field label="技能文件" required validationMessage={importForm.file && !validLocalUpload(importForm.file) ? "请选择不超过 1 MB 的 .md 或 12 MB 的 .zip 文件。" : undefined}>{control => <div><input {...control} ref={fileInput} type="file" accept=".md,.zip" className="visually-hidden" tabIndex={-1} onChange={event => changeImport("file", event.target.files?.[0] || null)} /><Button type="button" appearance="secondary" icon={<ArrowUpload20Regular />} onClick={() => fileInput.current?.click()}>选择文件</Button>{" "}<Text title={importForm.file?.name}>{importForm.file ? (importForm.file.name.length > 50 ? `${importForm.file.name.slice(0, 50)}…` : importForm.file.name) : "未选择文件"}</Text></div>}</Field> : <Field label="公开 HTTPS 链接" required><Input type="url" value={importForm.source_ref} placeholder="https://example.com/SKILL.md" onChange={(_, data) => changeImport("source_ref", data.value)} /></Field>}
        <Field label="Slug" required={importForm.tab === "external"} hint={importForm.tab === "local" ? "留空使用文件名" : undefined}><Input value={importForm.slug} onChange={(_, data) => changeImport("slug", data.value)} /></Field>
        <Field label="名称（可选）"><Input value={importForm.name} onChange={(_, data) => changeImport("name", data.value)} /></Field>
        <Field label="描述（可选）"><Textarea value={importForm.description} onChange={(_, data) => changeImport("description", data.value)} /></Field>
        <Field label="适用范围">{scopeSelect(importForm.scope, value => changeImport("scope", value))}</Field>
        <DialogActions><Button type="button" disabled={busy} onClick={() => setImportForm(null)}>取消</Button><Button appearance="primary" type="submit" disabled={busy || !importValid}>{busy ? "导入中..." : "导入"}</Button></DialogActions>
      </form> : null}
    </FormDialog>
    <ConfirmDialog open={Boolean(deleteTarget)} title="删除推荐技能" detail={`确认删除“${deleteTarget?.name || "该技能"}”？删除后将不再向用户推荐，不影响用户已复制的副本。`} confirmLabel="删除" destructive busy={busy} onCancel={() => !busy && setDeleteTarget(null)} onConfirm={() => { if (deleteTarget) void mutate(() => client.request(resourcePath(ADMIN_SKILLS, deleteTarget.id), { method: "DELETE" }), () => setDeleteTarget(null), "已删除"); }} />
  </>;
}
