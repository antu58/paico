import {mix,step} from "./matrix";

export type Mode="idle"|"ponder"|"work";
export type Pose={
  t:number; workTime:number; thinkTime:number; ponder:number; work:number;
  doze:number; wake:number; flop:number; blink:number; look:number; poke:number;
  swim:number; dragX:number; dragY:number; move:number;
};

// One clock per mounted portrait. Wall time never advances a hidden scene.
export function animate(mode:Mode,draw:(pose:Pose)=>void,fail:()=>void){
  let raf=0,timer=0,visible=false,settled=false;
  let last:number|undefined, t=0, idleDue=0, idleSince=0, transition=-1;
  let ponder=+(mode==="ponder"),work=+(mode==="work"),fromP=ponder,fromW=work;
  let thinkStart=.68,workStart=.69,poked=-10,doze=0,hold=0,waking=-1;
  let x=0,y=0,targetX=0,targetY=0,move=0;

  function cancel(){
    cancelAnimationFrame(raf); clearTimeout(timer);
    raf=timer=idleDue=0;
    last=undefined;
  }
  function request(){
    if(!visible || raf || settled)return;
    clearTimeout(timer);timer=0;
    raf=requestAnimationFrame(frame);
  }
  function wake(){
    if(doze){hold=doze;waking=t;}
    idleSince=t;settled=false;idleDue=0;
    request();
  }
  function frame(now:number){
    raf=0;
    const dt=last===undefined?0:Math.min(.08,Math.max(0,(now-last)/1000));
    last=now; t+=dt;
    const nap=mode==="idle" ? t-idleSince-60 : -1;
    const age=t-poked;
    const u=step(0,.52,t-transition);
    ponder=mix(fromP,+(mode==="ponder"),u);
    work=mix(fromW,+(mode==="work"),u);
    const spring=1-Math.exp(-dt*(targetX||targetY?24:11));
    x=mix(x,targetX,spring);y=mix(y,targetY,spring);move*=Math.exp(-dt*6);
    const moving=Math.abs(x-targetX)+Math.abs(y-targetY)+Math.abs(move)>.001;
    const nod=.38*(step(.22,.93,nap)-step(.94,1.34,nap));
    doze=nod+step(1.55,3.28,nap)-step(5.27,5.53,nap)+hold*(1-step(0,.42,t-waking));
    const blink=(v:number,c:number)=>1-step(.015,.12,Math.abs(v-c));
    try {
      draw({t,ponder,work,doze,thinkTime:Math.max(0,t-thinkStart),workTime:Math.max(0,t-workStart),
        wake:step(5.27,5.47,nap)-step(5.47,6.15,nap),
        blink:Math.max((1-ponder)*blink(t%4.91,2.26),(1-ponder)*blink(t%8.18,6.42),blink(nap,6.21),blink(nap,6.54),blink(age,.18)),
        swim:2.1*(1-step(-.04,.47,t))-.091*(step(.34,.49,t)-step(.49,.71,t)),
        flop:Math.sin(t*Math.PI/.34)*(1-step(.22,.7,t)),look:.13*Math.sin(t*1.93),
        poke:age<.72?Math.sin(age*16)*Math.exp(-age*5)*1.75:0,move,dragX:x,dragY:y});
    } catch { fail();return; }
    if(nap>=8){settled=true;cancel();return;}
    if(nap>=3.28 && t<idleSince+65.27){
      // No frames during deep sleep, only one alarm for the wake-up pose.
      last=undefined;
      timer=window.setTimeout(()=>{t=idleSince+65.27;request();},(5.27-nap)*1000);
    }else if(mode!=="idle" || u<1 || t<.71 || age<.72 || moving || t-waking<.42 || nap>=0){
      request();
    }else{
      // Approach the next 50ms boundary, then draw in sync with the display.
      idleDue=Math.max(idleDue+50,now+25);
      timer=window.setTimeout(request,Math.max(0,idleDue-performance.now()-8));
    }
  }
  return {
    visible(value:boolean){
      if(visible===value)return;
      visible=value;
      if(visible)request();else cancel();
    },
    mode(next:Mode){
      if(mode===next)return;
      fromP=ponder;fromW=work;transition=t;mode=next;
      if(next==="ponder" && ponder<.01)thinkStart=t;
      if(next==="work" && work<.01)workStart=t+.46;
      wake();
    },
    drag(dx:number,dy:number){
      const angle=.59*Math.tanh(dx/70);
      move=Math.max(-1,Math.min(1,(angle-targetX)*6));
      targetX=angle;targetY=.35*Math.tanh(dy/60);wake();
    },
    poke(){poked=t;wake();},
  };
}
export type Motion=ReturnType<typeof animate>;
