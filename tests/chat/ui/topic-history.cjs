// The loopback server retains 1,000 rows. Only the visible page and the
// requested cursor travel over HTTP. Stream chunks use the regular SSE path.
const assert = require("node:assert/strict");

module.exports = function history(main, message) {
  const detail="## 展厅的灯光方案\n\n**展柜 A** 调整灯光后，从三个角度检查反光。\n\n"+
    "- 入口保留通道\n- 核对设备高度\n- 手机和平板分别验收\n\n```js\n"+
    Array.from({length:16},(_,n)=>"checkLight("+n+", 'room-a');").join("\n")+"\n```\n\n"+
    "注意拍摄角度，记录暗部的亮度。".repeat(18);
  const rows=Array.from({length:1000},(_,i)=>message("h"+(i+1),{position:i+1,
    role:i%4===3?"user":"assistant",turn_id:i===999?"flow":undefined,
    activity_turn_id:i%4===1?"step-"+i:undefined,
    content:"HIST-"+(i+1)+"\n\n"+[detail,"检查照明配置，正在核对样片。","已核对，展柜没有反光。","核对下一组灯光。"][i%4]}));
  Object.assign(main,{active_turn_id:"flow",status:"running",messages:rows.slice(-30),next_before_cursor:"p971"});
  let pages=0;
  function older(params) {
    assert.equal(params.get("message_limit"),"48");
    const end=Number(params.get("before_cursor")?.slice(1))-1, start=Math.max(0,end-48);
    assert.equal(end,970-48*pages++);
    return {items:rows.slice(start,end),has_more:!!start,next_before_cursor:start?"p"+(start+1):""};
  }
  async function verify(page, emit, shot) {
    const view=page.locator(".chat-scroll");
    await page.locator("#message-h1000").waitFor({state:"attached"});
    await page.locator(".stream-thinking").waitFor();
    // Let the initial SSE ready snapshot settle before paging.
    await page.waitForTimeout(500);
    const cdp=await page.context().newCDPSession(page);
    const heap=async()=>{await cdp.send("HeapProfiler.collectGarbage");return Math.round((await cdp.send("Runtime.getHeapUsage")).usedSize/104857.6)/10;};
    const counts=()=>view.evaluate(el=>({rows:el.querySelectorAll("[data-message-id]").length,nodes:el.querySelectorAll("*").length}));
    const initial=await counts(), firstMiB=await heap();
    assert.equal(initial.rows,30);
    const loads=[];
    let peakRows=initial.rows, peakNodes=initial.nodes, drift=0;
    for(let i=971;i>1;i=Math.max(1,i-48)) {
      const start=performance.now();
      const anchor=await view.evaluate((el,i)=>{
        el.scrollTop=0;
        return document.getElementById("message-h"+i).getBoundingClientRect().top;
      },i);
      await page.waitForFunction(i=>document.getElementById("message-h"+(i-1)),i,{timeout:15000});
      const delta=await page.evaluate(async i=>{
        await new Promise(requestAnimationFrame);
        return document.getElementById("message-h"+i).getBoundingClientRect().top;
      },i);
      drift=Math.max(drift,Math.abs(anchor-delta));
      loads.push(Math.round(performance.now()-start));
      const {rows,nodes}=await counts();
      peakRows=Math.max(peakRows,rows); peakNodes=Math.max(peakNodes,nodes);
    }
    assert.equal(pages,21);
    await view.evaluate(el=>{el.scrollTop=0;});
    const loadedMiB=await heap();
    await shot("history");
    const scroll=await view.evaluate(async el=>{
      const times=[];let empty=0,peak=0,furthest=0;
      for(let i=0;i<180;i++){
        times.push(await new Promise(requestAnimationFrame));
        el.scrollTop+=i<90?280:-280;
        peak=Math.max(peak,el.querySelectorAll("[data-message-id]").length);
        furthest=Math.max(furthest,el.scrollTop);
        const {x,y,width,height}=el.getBoundingClientRect();
        if(![.22,.5,.78].some(k=>document.elementFromPoint(x+width/2,y+height*k)?.closest("[data-message-id]")))empty++;
      }
      return {times,empty,peak,furthest};
    });
    await view.evaluate(el=>{el.scrollTop=el.scrollHeight;});
    await page.locator("#message-h1000").waitFor({state:"attached"});
    await page.waitForFunction(()=>{const el=document.querySelector(".chat-scroll");return el.scrollHeight-el.scrollTop-el.clientHeight<2;});
    const frame=await view.evaluateHandle(el=>{
      const times=[];let id=0, drift=0, rewritten=0;
      const observer=new MutationObserver(records=>{rewritten+=records.length;});
      el.querySelectorAll("[data-message-id] .markdown").forEach(m=>observer.observe(m,{childList:true,characterData:true,subtree:true}));
      const before=[window.__historyMd,window.__historyParse,window.__historyEval];
      function sample(t){times.push(t);drift=Math.max(drift,el.scrollHeight-el.scrollTop-el.clientHeight);id=requestAnimationFrame(sample);}
      id=requestAnimationFrame(sample);
      return ()=>{cancelAnimationFrame(id);observer.disconnect();return {times,drift,rewritten,
        history:[window.__historyMd,window.__historyParse,window.__historyEval].map((n,i)=>n==null?null:n-before[i])};};
    });
    const send=(kind,seq,delta)=>emit("chat.stream."+kind,main.id,{session_id:main.id,bot_id:main.bot_id,turn_id:"flow",seq,delta});
    send("start",0);
    for(let i=1;i<=180;i++){
      send("delta",i,i===180?"全部复核完成。":i%32===1?"\n\n**检查结果**\n\n":"样片正常。");
      await new Promise(resolve=>setTimeout(resolve,12));
    }
    await page.locator("[data-live-stream]").filter({hasText:"全部复核完成。"}).waitFor();
    const live=await frame.evaluate(read=>read());
    await shot("live");
    const timing=times=>{
      const gaps=times.slice(1).map((t,i)=>t-times[i]).sort((a,b)=>a-b);
      return {frames:times.length,fps:Math.round(1000*gaps.length/(times.at(-1)-times[0])),p95:Math.round(gaps[Math.floor(gaps.length*.95)]),max:Math.round(gaps.at(-1)),over34:gaps.filter(n=>n>34).length};
    };
    peakRows=Math.max(peakRows,scroll.peak);
    console.log(JSON.stringify({initial,pages,peakRows,peakNodes,firstMiB,loadedMiB,finalMiB:await heap(),furthest:scroll.furthest,finalRows:(await counts()).rows,
      prependDrift:drift,loadMs:loads,scroll:timing(scroll.times),emptyFrames:scroll.empty,
      stream:timing(live.times),tailDrift:live.drift,rewritten:live.rewritten,oldMarkdownRenderParseRows:live.history}));
    assert(peakRows<=160 && !scroll.empty && drift<2 && live.drift<2 && !live.rewritten && !live.history[0] && !live.history[1]);
    await cdp.detach();
  }
  return {older,verify};
};
