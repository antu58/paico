import {B,Bt,down,join,matrix,plus,project,step,transform,unrotate,type Matrix} from "./matrix";
import type {Arm,Mesh} from "./model";
import type {Pose} from "./motion";

const {PI,cos,sin}=Math;
export const keyboard:Mesh[]=[];
export const travel=.041, pitchX=.307;
const pitchY=.223;

// Rounded, bevelled solids. The rim, deck and every key use the same depth
// buffer as the arms. Local XY follows the deck, +Z is its surface normal.

function solid(w:number,d:number,r:number,bottom:number,top:number,bevel:number,colors:number[][],key?:Mesh["key"]){
 const q:number[]=[],tri:number[]=[],steps=6,n=4*(steps+1)
 const rings=[[bottom,bevel*.64],[bottom+bevel*.57,0],[top-bevel,0],[top-bevel*.28,bevel*.27],[top,bevel]]
 for(let [k,[z,inset]] of rings.entries()){
  for(let i=0;i<4;i++)for(let j=0;j<=steps;j++){
   const a=PI*.5*(i+j/steps),sx=i===0||i===3?1:-1,sy=i<2?1:-1
   const shade=1+(.035*sin(a)-.045*cos(a))*(k===4?.22:1)
   q.push((w/2-r)*sx+(r-inset)*cos(a),(d/2-r)*sy+(r-inset)*sin(a),z,0,0,1,...colors[k].map(c=>Math.min(1,c*shade/255)),0,0)
  }
  for(let i=0;i<n;i++){
   let a=k*n+i,b=k*n+(i+1)%n
   if(k)tri.push(a-n,b-n,b,a-n,b,a)
   else tri.push(0,b,a)
   if(k===4)tri.push(k*n,a,b)
  }
 }
 keyboard.push({kind:11,vertices:new Float32Array(q),indices:new Uint16Array(tri),key})
}
function makeKeyboard(){
 solid(1.681,.767,.131,-.106,-.056,.018,[[92,102,149],[123,136,191],[167,180,226],[203,213,255],[97,111,169]])
 solid(1.618,.718,.111,-.063,-.048,.005,[[94,99,152],[93,103,163],[112,120,175],[125,136,194],[63,75,138]])
 for(let row=-1;row<=1;row++)for(let col=-2;col<=2;col++){
  if(row===-1&&Math.abs(col)===1)continue
  let space=row===-1&&col===0
  solid(space?.884:.252,.169,.048,-.054,.036,.018,space?
   [[133,146,213],[158,170,225],[176,193,239],[218,232,255],[209,224,255]]:
   [[145,153,192],[166,177,218],[193,204,238],[255,255,255],[247,250,255]],{row,col,x:col*pitchX,y:row*pitchY})
 }
}
makeKeyboard();

const dot=(a:number[],b:number[])=>a[0]*b[0]+a[1]*b[1]+a[2]*b[2]
// Two phrases share the same keys and clock. The head follows the larger
// four-stroke arcs, with slower trailing motion in the back arms and hat.
const strokes=[.146,.318,.485,.649,.827,.995,1.156,1.325],bar=1.776
export function writing(f:Pose){
 const t=f.workTime, amount=f.work*step(.26,.69,f.t)
 const drive=step(.32,.99,amount),show=step(.54,.982,amount),reach=step(.03,.68,amount)
 const n=Math.floor(t/bar),s=t%bar,sign=n%2?-1:1
 const arc=(a:number,b:number,c:number,d:number)=>step(a,b,s)-step(c,d,s)
 const check=arc(1.354,1.51,1.576,1.748)
 const nod=arc(1.57,1.678,1.687,1.775)
 const squeeze=arc(.396,.524,.616,.743)+arc(1.077,1.22,1.277,1.429)
 const wave=(z:number)=>{
  const p=s-z
  const phase=2*PI*(p-.212)/.674
  const strength=step(0,.156,p)*(1-step(1.27,1.656,p))
  return strength*sign*(cos(phase)*(.83+.19*cos(PI*(p-.214)/.674))+.085*sin(phase*2))
 }
 const rock=wave(0),late=wave(.086),lead=wave(-.04)
 const pulse=arc(.112,.218,.238,.415)+arc(.455,.552,.584,.741)+arc(.792,.886,.921,1.082)+arc(1.125,1.223,1.265,1.433)
 const hands=[-1,1].map(side=>{
  let fall=0,pressure=0,high=0
  for(let [i,k] of strokes.entries()){
   const at=k-.019,accent=i===0||i===4||i===7
   if((i%2?1:-1)*sign===side){
    fall+=arc(at-.118,at-.017,at+.062,at+.159)
    pressure+=arc(at-.017,at+.016,at+.026,at+.062)
   }else high+=(accent?1:.75)*arc(at-.118,at+.009,at+.026,at+.156)
  }
  return {side,fall:fall*step(.92,.98,amount),pressure:pressure*step(.98,1,amount),high:drive*high}
 })

 const plane=matrix(.866,-.791+.008*sin(t*2.2),1.481,-.91,.51,.015)
 const deck=join(plane,matrix(.32*(1-show),0,-.15*(1-show),0,0,-.12*(1-show),show,show,show))
 return {rock,late,lead,check,nod,squeeze,pulse,hands,plane,deck,drive,show,reach,sweep:sign*.33*check}
}
export type Writing=ReturnType<typeof writing>;

export function keyPose({key}:Mesh,g:Writing,desk:Matrix) {
 if(!key)return {transform:desk};
 const hand=g.hands[key.col<0?0:1];
 const pressed=key.row===0 && Math.abs(key.col)===1;
 return {transform:join(desk,matrix(key.x,key.y,pressed?-hand.pressure*travel:0)),
   shadow:[hand.side*pitchX-key.x,-key.y,.28+.24*hand.fall]};
}

// Follow the bind axis out of the bell, pass outside its rim, approach
// from above the last row, then align the terminal bone with the key normal.
export function typingPath(o:Arm,g:Writing,body:Matrix){
 const hand=g.hands[o.side<0?0:1],start=o.bind[0]
 const col=o.side*pitchX,normal=unrotate(body,transform(g.plane,[0,0,1],0),0)
 const desk=(x:number,y:number,z:number)=>unrotate(body,transform(g.plane,[x,y,z]))
 const angles=(dir:number[])=>{
  const [x,y,z]=transform(Bt,dir,0)
  let a=Math.atan2(y,-z)
  if(a>PI*.75)a-=2*PI
  return [a,-Math.atan2(x,Math.hypot(y,z))]
 }
 const axis=plus([0,0,0],normal,-1)
 const [a,b]=angles(axis)
 const capRot=join(B,join(matrix(0,0,0,a),join(matrix(0,0,0,0,b),Bt)))
 let support=Infinity
 for(let p of o.cap)support=Math.min(support,dot(transform(capRot,p,0),normal))
 const gap=(1-hand.fall)*(.11+.012*g.check+.052*g.drive+.248*hand.high)
 const lift=gap-travel*hand.pressure
 const flick=hand.high*(1-hand.fall)
 const touch=desk(col+o.side*.063*flick,.054*flick,.036-support+lift)
 const [x,y]=o.socket
 const p=[start,project(x,y-.116,o.side>0?-.167:-.226),project(x-(o.side>0?.004:.04),-.854,o.side>0?-.187:-.251),
  desk(col+o.side*.043*flick,.48,.122+.155*flick),desk(col+o.side*.084*flick,.229+.046*flick,.217+lift*.54+.060*flick),touch]
 const m=p.map((_,j)=>!j?plus([0,0,0],down,-.38):j===5?plus([0,0,0],axis,.231):plus(p[j+1],p[j-1],-1).map(n=>n*.5))
 return (u:number)=>{
  const j=Math.min(4,Math.floor(u*5)),r=u*5-j,s=1-r
  const vec=(a:number,b:number,c:number,d:number)=>p[j].map((v,k)=>v*a+p[j+1][k]*b+m[j][k]*c+m[j+1][k]*d)
  const pt=vec(s*s*(1+2*r),r*r*(1+2*s),r*s*s,-s*r*r)
  const dir=vec(-6*r*s,6*r*s,s*(1-3*r),r*(3*r-2))
  const offset=transform(Bt,plus(pt,plus(start,down,-o.length*u),-1),0)
  return [...offset,...angles(dir)]
 }
}
