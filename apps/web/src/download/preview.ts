export type PreviewStatus = "run" | "att" | "done" | "read";
export type PreviewThread = {
  id: string; title: string; st: PreviewStatus;
  userMsg: string; reply: string; cardType: "running" | "decision" | "connector";
  nodeName: string; cmd: string; note: string;
};
export type PreviewBot = { id: string; name: string; desc: string; avIdx: number; open: boolean; threads: PreviewThread[] };

// Fictional preview, entirely in memory; never invokes a device or the workbench API.
export const HERO_BOTS: readonly PreviewBot[] = [
  {
    id: 'ella', name: '艾拉', desc: '个人工作台总入口', avIdx: -1, open: true,
    threads: [
      {
        id: 't1', title: 'MacBook 本机构建与回归', st: 'run',
        userMsg: '把客户端最新改动在我本机 MacBook Pro 上打包并跑一遍冒烟测试。',
        reply: '已按「PaiCo 客户端」项目上下文路由至你的在线本机节点执行，完成后会把测试摘要直接发回本会话：',
        cardType: 'running',
        nodeName: 'MacBook Pro · 本机节点',
        cmd: 'pnpm --filter desktop build && ./scripts/smoke-check.sh',
        note: '已复用本机默认执行引擎与本地构建缓存'
      },
      {
        id: 't2', title: '生产发布前权限确认', st: 'att',
        userMsg: '检查完变更后帮我同步更新测试网关配置。',
        reply: '本机节点在写入生产证书目录前触发了直通确认卡（无需云端转述），你点选后任务立即原地续跑：',
        cardType: 'decision',
        nodeName: 'MacBook Pro · 节点直通决策卡',
        cmd: '确认授权写入 deploy/dev/certs/ 并重载网关？',
        note: '决策同步推送至你的 iPhone 与桌面端，任一端点击即生效'
      },
      {
        id: 't3', title: '飞书告警自动排查回执', st: 'done',
        userMsg: '【飞书入站】推送服务延迟波动，请核查近 10 分钟日志。',
        reply: '已通过云电脑节点只读拉取日志并比对项目共享记录，定位为上游回调超时重试；排查摘要已自动回复至原飞书群，未改动任何线上配置。',
        cardType: 'connector',
        nodeName: '云电脑 · 飞书连接器入站',
        cmd: '来源：飞书研发告警群（研发告警）',
        note: '已完成排查并同步归档至项目动态'
      },
      {
        id: 't6', title: '本周工作台进度', st: 'read',
        userMsg: '帮我整理这周的工作台进度。',
        reply: '已整理本周项目进展，完成项和后续计划均已归档。',
        cardType: 'connector',
        nodeName: '共享项目 · 任务与动态',
        cmd: '本周进度汇总',
        note: '已同步到共享项目'
      },
    ]
  },
  {
    id: 'dev', name: '研发派派', desc: '代码实现与设备排障', avIdx: 2, open: false,
    threads: [
      {
        id: 't4', title: '远程终端排查 Docker 卷空间', st: 'read',
        userMsg: '看看云电脑的构建卷还剩多少空间。',
        reply: '已连接云电脑执行磁盘巡检，当前工作区剩余 42.8 GB，旧缓存镜像已为你整理清理清单。',
        cardType: 'connector',
        nodeName: '云电脑 · 在线节点',
        cmd: 'df -h /data/worker-workspaces',
        note: '设备独立记忆已更新当前卷挂载路径'
      }
    ]
  },
  {
    id: 'ops', name: '项目统筹', desc: '共享项目与跨派派进度', avIdx: 3, open: false,
    threads: [
      {
        id: 't5', title: '双端发版里程碑核对', st: 'read',
        userMsg: '汇总这周所有派派在 PaiCo 项目上的完成项。',
        reply: '已拉取项目 #04 共享任务与动态：4 端客户端打包、实时通知与连接器验收均已完成。',
        cardType: 'connector',
        nodeName: '共享项目 #04 · 任务与动态',
        cmd: '跨派派共享项目进度已同步',
        note: '所有关联派派均可直接读取最新里程碑'
      }
    ]
  },
];

export type PreviewState = {
  selectedTid: string;
  opened: string[];
  decision: "pending" | "approved" | "declined";
};

export const initialPreview: PreviewState = { selectedTid: "t1", opened: ["ella"], decision: "pending" };
export type PreviewEvent = { type: "toggle"; id: string } | { type: "select"; id: string } | { type: "approve" | "decline" };

export function updatePreview(state: PreviewState, event: PreviewEvent): PreviewState {
  switch (event.type) {
    case "toggle":
      if (!HERO_BOTS.some(bot => bot.id === event.id)) return state;
      return { ...state, opened: state.opened.includes(event.id) ? state.opened.filter(id => id !== event.id) : [...state.opened, event.id] };
    case "select": {
      const bot = HERO_BOTS.find(bot => bot.threads.some(thread => thread.id === event.id));
      if (!bot) return state;
      return { ...state, selectedTid: event.id, opened: state.opened.includes(bot.id) ? state.opened : [...state.opened, bot.id] };
    }
    case "approve":
    case "decline":
      return state.decision === "pending" ? { ...state, decision: event.type === "approve" ? "approved" : "declined" } : state;
  }
}

export function threadStatus(state: PreviewState, thread: PreviewThread): PreviewStatus {
  return thread.cardType === "decision" && state.decision !== "pending" ? state.decision === "approved" ? "run" : "read" : thread.st;
}
