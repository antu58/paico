import { afterEach, describe, expect, it, vi } from "vitest";
import { createPreviewApi } from "./preview";
import { previewSeed } from "./seed";
import { maxAttachmentBytes } from "./attachments";
import { needsDeleteConfirmation } from "./sessions";
afterEach(() => vi.unstubAllGlobals());

const createApi = () => {
  const memory=new Map<string,string>();
  const storage={getItem:(key:string)=>memory.get(key)||null,setItem:(key:string,value:string)=>{memory.set(key,value);}};
  return {memory,storage,api:createPreviewApi(storage,0)};
};
const used = (state: Awaited<ReturnType<ReturnType<typeof createPreviewApi>["load"]>>) => state.nodes.find(n=>n.type==="cloud")!.storage_used_bytes!;
const context = {bot_id:"bot-orange",session_id:"session-architecture"};
const png = () => new File([new Uint8Array([137,80,78,71,13,10,26,10])],"shot.png",{type:"image/png"});
const text = () => new File(["hello attachment"],"source.ts",{type:"text/plain"});

describe("preview chat attachment lifecycle",()=>{
  it("counts drafts immediately, cancels them, binds image-only messages, preserves bytes and releases them on deletion",async()=>{
    const {api,storage}=createApi(); const initial=used(await api.load());
    const canceled=await api.uploadAttachment(text(),context);
    expect(used(await api.load())).toBe(initial+canceled.size_bytes);
    await api.deleteAttachment(canceled.id);
    expect(used(await api.load())).toBe(initial);
    await expect(api.attachmentContent(canceled.id)).rejects.toThrow("附件不存在");
    const image=await api.uploadAttachment(png(),context), file=await api.uploadAttachment(text(),context);
    expect(image.kind).toBe("image");expect(file.kind).toBe("file");
    expect(used(await api.load())).toBe(initial+image.size_bytes+file.size_bytes);
    const sent=await api.send({session_id:context.session_id,content:"",agent_id:"",attachment_ids:[image.id,file.id]},()=>{});
    const session=sent.sessions.find(s=>s.session_id===context.session_id)!;
    expect(session.messages.find(m=>m.role==="user")).toMatchObject({content:"",attachments:[image,file]});
    expect(needsDeleteConfirmation({...session,has_unread:false})).toBe(true);
    expect(used(sent)).toBe(initial+image.size_bytes+file.size_bytes);
    await expect(api.deleteAttachment(image.id)).rejects.toThrow("已发送");
    const restored=createPreviewApi(storage,0);
    expect(new Uint8Array(await (await restored.attachmentContent(image.id)).arrayBuffer())).toEqual(new Uint8Array(await png().arrayBuffer()));
    expect(await (await restored.attachmentContent(file.id)).text()).toBe("hello attachment");
    await restored.send({session_id:context.session_id,content:"图里是什么？",agent_id:""},()=>{});
    expect((await restored.load()).sessions.find(s=>s.session_id===context.session_id)?.messages[0].attachments).toEqual([image,file]);
    const deleted=await restored.mutate({type:"session.delete",session_id:context.session_id});
    expect(used(deleted)).toBe(initial);
    await expect(restored.attachmentContent(image.id)).rejects.toThrow("附件不存在");
    await expect(restored.attachmentContent(file.id)).rejects.toThrow("附件不存在");
  });
  it("enforces remaining quota, per-file size and draft session isolation before binding",async()=>{
    vi.stubGlobal("navigator", { language: "zh-CN" });
    const {api,memory}=createApi();
    const seed=previewSeed(),cloud=seed.nodes.find(n=>n.type==="cloud")!;
    cloud.storage_quota_bytes=cloud.storage_used_bytes!+10;
    memory.set("skiff.preview.v2",JSON.stringify(seed));
    await expect(api.uploadAttachment(text(),context)).rejects.toThrow("个人云空间不足");
    expect(used(await api.load())).toBe(cloud.storage_used_bytes);
    await expect(api.uploadAttachment(new File([new Uint8Array(maxAttachmentBytes+1)],"large.bin"),context)).rejects.toThrow("20 MB");
    const image=await api.uploadAttachment(png(),context);
    await expect(api.send({session_id:"session-launch",content:"",agent_id:"",attachment_ids:[image.id]},()=>{})).rejects.toThrow("不属于当前会话");
    await expect(api.send({session_id:context.session_id,content:"",agent_id:"",attachment_ids:[image.id,image.id]},()=>{})).rejects.toThrow("5 个");
    await api.deleteAttachment(image.id);
    expect(used(await api.load())).toBe(cloud.storage_used_bytes);
  });
  it("deletes both retained attachments and unfinished drafts for a removed member",async()=>{
    const {api,memory}=createApi();const seed=previewSeed();seed.workers=[];memory.set("skiff.preview.v2",JSON.stringify(seed));const initial=used(await api.load());
    const image=await api.uploadAttachment(png(),context);
    const draft=await api.uploadAttachment(text(),{session_id:"session-launch"});
    await api.send({session_id:context.session_id,content:"内容",agent_id:"",attachment_ids:[image.id]},()=>{});
    const deleted=await api.mutate({type:"bot.delete",bot_id:context.bot_id});
    expect(used(deleted)).toBe(initial);
    await expect(api.attachmentContent(image.id)).rejects.toThrow();
    await expect(api.attachmentContent(draft.id)).rejects.toThrow();
  });
});
