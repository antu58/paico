import catalogue from "../../../../packages/flat-avatars/manifest.json";
import { HERO_BOTS, initialPreview, threadStatus, updatePreview, type PreviewEvent, type PreviewStatus } from "./preview";

const base = import.meta.env.BASE_URL;
const composeIcon = '<svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M9.5 2.5H4a1.5 1.5 0 0 0-1.5 1.5v8A1.5 1.5 0 0 0 4 13.5h8a1.5 1.5 0 0 0 1.5-1.5V6.5"/><path d="M12.2 2.3a1.3 1.3 0 0 1 1.8 1.8L8.2 9.9l-2.4.6.6-2.4 5.8-5.8Z"/></svg>';
const labels: Record<PreviewStatus, string> = { run: "节点执行中", att: "等待你确认", done: "完成未读", read: "已读完成" };
const ring = (status: PreviewStatus) => `<span class="ring ${status}" title="${labels[status]}"></span>`;
const avatar = (index: number) => `<img src="${base}flat-avatars/${(index === -1 ? catalogue.exclusiveAvatar : catalogue.avatars[index]).svg}" alt="">`;

export function mountPreview() {
  const sidebar = document.getElementById("heroSidebar")!;
  const main = document.getElementById("heroMain")!;
  const mobile = document.getElementById("mobileFloat")!;
  const strip = document.createElement("span");
  strip.className = "avatar-strip";
  for (const item of catalogue.avatars) {
    const tile = document.createElement("span");
    tile.className = "mp";
    tile.title = item.name;
    const img = document.createElement("img");
    img.src = base + "flat-avatars/" + item.svg;
    img.alt = item.name;
    tile.append(img);
    strip.append(tile);
  }
  document.getElementById("miniPais")!.prepend(strip);
  let state = initialPreview;

  function dispatch(event: PreviewEvent) {
    // Preserve keyboard focus through a render when the same control remains.
    const focus = (document.activeElement as HTMLElement | null)?.dataset.preview;
    state = updatePreview(state, event);
    render();
    if (focus) {
      const replacement = Array.from(document.querySelectorAll<HTMLElement>("[data-preview]"))
        .find(element => element.dataset.preview === focus);
      replacement?.focus({ preventScroll: true });
    }
  }
  function render() {
    sidebar.innerHTML = '<div class="sb-title-row"><span>对话</span><span style="opacity:.6;font-weight:400;">＋</span></div>';
    const activeBot = HERO_BOTS.find(bot => bot.threads.some(thread => thread.id === state.selectedTid))!;
    const activeThread = activeBot.threads.find(thread => thread.id === state.selectedTid)!;
    for (const bot of HERO_BOTS) {
      const open = state.opened.includes(bot.id);
      const row = document.createElement("button");
      row.className = `pai-r${!open && bot.id === activeBot.id ? " sel" : ""}`;
      row.type = "button";
      row.dataset.preview = bot.id;
      row.setAttribute("aria-expanded", String(open));
      row.title = `${bot.name} — ${bot.desc}`;
      row.innerHTML = `
        <span class="av-s">${avatar(bot.avIdx)}</span>
        <span class="p-meta"><span class="p-n">${bot.name}</span>${!open && bot.threads.length ? `<span class="fold-cnt">${bot.threads.length}</span>` : ""}</span>
        <span class="c-btn" aria-hidden="true">${composeIcon}</span>`;
      row.onclick = () => dispatch({ type: "toggle", id: bot.id });
      sidebar.append(row);
      if (!open) continue;
      const list = document.createElement("div");
      list.className = "th-list";
      for (const thread of bot.threads) {
        const status = threadStatus(state, thread);
        const selected = thread.id === state.selectedTid;
        const item = document.createElement("button");
        item.type = "button";
        item.dataset.preview = thread.id;
        item.className = `th-r ${selected ? "sel" : ""} ${status !== "read" ? "hi" : ""}`;
        item.setAttribute("aria-pressed", String(selected));
        item.innerHTML = `<span class="th-t">${thread.title}</span>${status !== "read" ? `<span class="st-slot">${ring(status)}</span>` : ""}`;
        item.onclick = () => dispatch({ type: "select", id: thread.id });
        list.append(item);
      }
      sidebar.append(list);
    }

    const status = threadStatus(state, activeThread);
    const declined = activeThread.cardType === "decision" && state.decision === "declined";
    const actions = activeThread.cardType === "decision"
      ? state.decision === "pending"
        ? '<div class="node-actions"><button class="mini-btn ok" data-preview="approve">允许并续跑</button><button class="mini-btn" data-preview="decline">暂不执行</button></div>'
        : `<div class="node-actions"><span class="mini-btn result ${declined ? "" : "success"}">${declined ? "已取消，节点未执行" : "✓ 已确认，节点已唤醒续跑"}</span></div>`
      : activeThread.cardType === "running"
        ? '<div class="node-actions"><span class="mini-btn result">打开远程终端</span><span class="mini-btn result">查看设备日志</span></div>'
        : "";
    main.innerHTML = `
      <div class="chat-hdr">
        <div class="chat-who">
          <div class="av-s" style="width:26px;height:26px;">${avatar(activeBot.avIdx)}</div>
          <div><strong>${activeThread.title}</strong><div><span>${activeBot.name} · 关联节点：${activeThread.nodeName.split("·")[0].trim()}</span></div></div>
        </div>
        <span class="status-chip">${ring(status)}<span>${declined ? "已取消" : labels[status]}</span></span>
      </div>
      <div class="msgs">
        <div class="msg-u">${activeThread.userMsg}</div>
        <div class="msg-b">
          <div class="av-s" style="width:24px;height:24px;margin-top:2px;">${avatar(activeBot.avIdx)}</div>
          <div class="msg-card">
            <div>${activeThread.reply}</div>
            <div class="node-card">
              <div class="node-card-top">
                <span class="node-tag"><i style="background:var(--p-st-${status});"></i><span>${activeThread.nodeName}</span></span><span>实时同步</span>
              </div>
              <div class="node-cmd">${activeThread.cmd}</div>
              <div style="font-size:11px;color:var(--p-muted);">${activeThread.note}</div>
              ${actions}
            </div>
          </div>
        </div>
      </div>
      <div class="composer">
        <span>给 ${activeBot.name} 下达任务，或选择在线设备执行…</span><span class="send-dot">↑</span>
      </div>`;
    const decisionStatus = state.decision === "pending" ? "att" : state.decision === "approved" ? "run" : "read";
    mobile.innerHTML = `
      <div class="mf-bar"></div>
      <div class="mf-top"><span>iPhone · 实时同步</span>${ring(decisionStatus)}</div>
      <div class="mf-alert">
        <div class="mf-alert-head"><i style="width:6px;height:6px;border-radius:99px;background:var(--p-st-${decisionStatus});"></i>
          <span>MacBook Pro ${state.decision === "pending" ? "待你确认" : state.decision === "approved" ? "已确认续跑" : "已取消"}</span></div>
        <p>${state.decision === "pending" ? "请求写入网关配置并重载服务，点击后本机任务立即续跑。" : state.decision === "approved" ? "确认已同步到电脑，节点继续执行。" : "取消已同步到电脑，节点未执行。"}</p>
        <div class="mf-btns">
          ${state.decision === "pending" ? '<button class="go" data-preview="mobile-approve">允许续跑</button>' : '<span>已处理</span>'}
          <button data-preview="mobile-details">查看详情</button>
        </div>
      </div>
      <div class="mf-status"><span>本机构建与回归</span>${ring("run")}</div>`;
    main.querySelector<HTMLElement>('[data-preview="approve"]')?.addEventListener("click", () => dispatch({ type: "approve" }));
    main.querySelector<HTMLElement>('[data-preview="decline"]')?.addEventListener("click", () => dispatch({ type: "decline" }));
    mobile.querySelector<HTMLElement>('[data-preview="mobile-approve"]')?.addEventListener("click", () => dispatch({ type: "approve" }));
    mobile.querySelector<HTMLElement>('[data-preview="mobile-details"]')?.addEventListener("click", () => dispatch({ type: "select", id: "t2" }));
  }
  render();
}
