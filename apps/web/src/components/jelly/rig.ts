import {B,Bt,join,matrix,mix,photoView,pivot,sat,step,type Matrix} from "./matrix";
import {keyboard,keyPose,typingPath,writing,type Writing} from "./keyboard";
import type {Arm,Mesh} from "./model";
import type {Pose} from "./motion";

const {PI,sin,cos}=Math;
// Only the near front arm cradles the cheek. Reach below the rim
// before curling up, and reverse those stages on interrupted transitions.
export function thought(clock:number,P:number){
 const s=clock%4
 const arc=(a:number,b:number,c:number,d:number)=>step(a,b,s)-step(c,d,s)
 const lean=arc(.6,1.5,2.8,3.46),answer=arc(2.84,3.44,3.46,3.97)
 const taps=arc(1.59,1.76,1.78,1.98)+arc(2.10,2.27,2.30,2.52)
 const h=P*arc(.49,1.49,2.8,3.57)
 const circle=Math.floor(clock/4)%3===2?2*PI*step(1.80,2.253,s):0
 return {lean:P*lean,answer:P*answer,taps,circle,
  reach:step(0,.52,h),lift:step(.48,1,h),
  glance:P*arc(.02,.57,2.78,3.36),blink:P*arc(2.26,2.49,2.53,2.79),
  idea:P*arc(2.80,3.10,3.13,3.57)}
}
type Thought=ReturnType<typeof thought>;

function cradle(o:Arm,u:number,h:Thought){
 const [x0,y0,z0]=o.socket
 const loop=1-cos(h.circle)
 const x3=-.565+.075*h.taps-.062*sin(h.circle)
 const y3=-1.055+.036*h.taps-.018*loop
 const z3=mix(-.344,.085,h.lift)+.073*h.taps+.043*loop
 const y2=mix(-.835,-1.178,h.lift),z2=mix(-.505,-.582,h.lift)
 const v=1-u
 function point(a:number,b:number,c:number,d:number){return v*v*v*a+3*v*v*u*b+3*v*u*u*c+u*u*u*d}
 function tangent(a:number,b:number,c:number,d:number){return 3*(v*v*(b-a)+2*v*u*(c-b)+u*u*(d-c))}
 // The native tip has a slight curve in its bind pose.
 let x=point(x0,x0,-.974,x3)-x0+.032*u**4
 let y=point(y0,y0,y2,y3)-y0+.043*u**1.6
 let z=point(z0,-.448,z2,z3)-z0+o.length*u
 let dx=tangent(x0,x0,-.974,x3),dy=tangent(y0,y0,y2,y3),dz=tangent(z0,-.448,z2,z3)
 let pitch=Math.atan2(dy,-dz)
 if(pitch>0)pitch-=2*PI
 return [x,y,z,pitch,-Math.atan2(dx,Math.hypot(dy,dz))]
}

export function armBones(o:Arm,parent:Matrix,f:Pose,h:Thought,g:Writing,body:Matrix){
 const {t,wake,flop,move,doze}=f
 const {front,side,bind,socket,length}=o
 const type=front&&g.reach?typingPath(o,g,body):null
 const phase=2.3*t+side*1.3+(front?0:1.15)
 const float=1-f.rest
 const sway=float*.017*sin(phase)+.024*move+.022*doze+.016*flop*side
 const dx=sway+float*side*.012+socket[0]*wake*(front?.40:.20)+(front?0:-.087*float+g.drive*.088*(g.late-g.rock))
 const dy=float*.018*cos(phase)-.026*flop+socket[1]*wake*(front?.40:.20)
 const dz=-.011*float*(1+sin(phase))-.04*wake
 const bones=[]
 for(let k=0;k<16;k++){
  const u=k/15,u2=u*u
  let x=dx*u2,y=dy*u2
  let z=dz*u2
  const down=length-2*dz*u
  const along=2*dy*u
  let pitch=Math.atan2(along,down),bend=-Math.atan2(2*dx*u,Math.hypot(down,along))
  if(type){
   const q=type(u)
   x=mix(x,q[0],g.reach);y=mix(y,q[1],g.reach);z=mix(z,q[2],g.reach)-.71*g.reach*(1-g.reach)*step(0,.57,u)
   pitch=mix(pitch,q[3],g.reach);bend=mix(bend,q[4],g.reach)
  }
  if(front&&side<0&&h.reach){
   const q=cradle(o,u,h)
   x=mix(x,q[0],h.reach);y=mix(y,q[1],h.reach);z=mix(z,q[2],h.reach)
   pitch=mix(pitch,q[3],h.reach);bend=mix(bend,q[4],h.reach)
  }
  const m=join(B,join(matrix(x,y,z,pitch,0,0),join(matrix(0,0,0,0,bend),Bt)))
  bones.push(join(parent,pivot(m,bind[k][0],bind[k][1],bind[k][2])))
 }
 return bones
}

type Draw=(part:Mesh,transforms:Matrix[],eye?:number[],shadow?:number[])=>void;

export function poseRig(parts:Mesh[],ornament:number,f:Pose,draw:Draw) {
 const {t,ponder:P,work:W,doze:D,wake:A,flop:F,blink,look,poke,move,swim,dragX,dragY}=f
 const h=thought(f.thinkTime,P*(1-step(.84,.92,W)))
 const g=writing(f)
 const float=1-f.rest
 const bob=float*.027*sin(t*2.12)+h.glance*.04+h.idea*.057
 const roll=h.lean*.21-h.answer*.091-.32*D+.065*A+float*.014*sin(t*1.36)+move*.028+poke*.032
 // The rigid view transform is shared by the board and character.
 const jointView=step(.015,.58,W)
 const stage=matrix(0,swim+.138*W+.105*Math.max(0,dragY)*W,0,
   dragY*.095*jointView,dragX*.59*jointView,0)
 const hat=ornament===8||ornament===6
 const room=hat?W:0
 const {rock,lead,late,pulse,squeeze}=g,H=g.drive
 const swing=H*(.238*rock-.049*(late-rock))
 const lift=H*((hat?.011:.044)-.094*pulse+.023*late)
 const groovePitch=H*(.094*pulse-.08+.074*g.check)
 const lag=H*(late-rock)
 const body=matrix(-.097*H*lead,bob+lift-.092*room-.033*D+.097*A+move*.024+.068*poke*(1-.68*room)+.03*P+.16*Math.max(0,dragY)*P+W*(.034*g.check-.031*g.nod),0,
   dragY*(1-jointView)*(1-.38*P)+.24*D+W*(.102-.136*g.check+.079*g.nod)+groovePitch-.05*h.glance-.046*F,dragX*(1-jointView)+.024*look+.044*W*g.sweep-.045*H*late,
   roll+swing+W*(1-H)*.019*(g.hands[0].fall-g.hands[1].fall))
 const character=join(stage,body)
 const bell=f.rest && f.camera ? join(character,photoView(f.camera,step(.46,1,f.rest))) : character
 const accessory=join(bell,pivot(matrix(0,float*.02*sin(t*3)+.015*lag+.055*F-.026*poke*(1-.6*room),0,.055*move,0,.115*lag+float*.038*sin(t*2.12-.7)-F*.13+poke*.11-.026*W*g.nod+D*.063),0,.65,0))

 for(const o of parts){
  if(o.kind===0)draw(o,[bell])
  else if(o.arm)draw(o,armBones(o.arm,bell,f,h,g,body))
  else if(o.kind===2){
   const left=o.left,xx=left?.235:.745,yy=left?.385:.30,zz=left?.65:.36
   const closed=sat(blink*(1-H*g.check)+H*(.12+.385*squeeze-.12*g.check)+D*1.25+h.blink+poke*.48)
   const dx=-.027*H*lead+.027*look+W*(.012-.047*g.check+.076*g.sweep+.011*(g.hands[1].fall-g.hands[0].fall))-.048*h.glance+.042*h.idea,dy=H*(.058-.05*g.check)+.070*h.glance+.035*h.idea+W*(-.064+.096*g.check)
   let eye=pivot(matrix(dx,dy,.017*closed+.038*W+Math.max(0,-dx)*(left?.43:1.14),0,0,0,1+closed*.14+.12*A,1-.86*closed+.16*A,1),xx,yy,zz)
   draw(o,[join(bell,eye)],[xx,closed*2.9])
  }else draw(o,[accessory])
 }
 if(g.show){
   const desk=join(stage,g.deck);
   for(const part of keyboard){
     const {transform,shadow}=keyPose(part,g,desk);
     draw(part,[transform],undefined,shadow);
   }
 }
}
