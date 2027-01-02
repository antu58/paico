import {gunzipSync} from "fflate";
import packed from "virtual:jelly-mesh";
import {B,project,sat,transform} from "./matrix";

export type Arm={front:boolean;side:number;socket:number[];length:number;bind:number[][];cap:number[][]};
export type Mesh={
  kind:number; vertices:Float32Array; indices:Uint16Array;
  arm?:Arm; left?:boolean; key?:{row:number;col:number;x:number;y:number};
};

// The editor stores axis-major deltas and reuses a unit sphere for small
// accessory parts. Decode once; no per-frame geometry uploads or readback.
function unpack(){
  const bytes=gunzipSync(Uint8Array.from(atob(packed),c=>c.charCodeAt(0)));
  let pos=0;
  function take<T>(Ctor:new (data:ArrayBufferLike,offset:number,n:number)=>T & {byteLength:number},n:number){
    const view=new Ctor(bytes.buffer,bytes.byteOffset+pos,n);
    pos+=(view.byteLength+3)&~3;
    return view;
  }
  function xyz(source:Int16Array|Int8Array,n:number,scale:number){
    const result=new Float32Array(n*3);
    for(let c=0;c<3;c++){
      let sum=0;
      for(let i=0;i<n;i++){
        sum=source[c*n+i]+(source instanceof Int16Array?sum:0);
        result[3*i+c]=sum/scale;
      }
    }
    return result;
  }
  const shadow:Uint8Array[]=[], models=[];
  let sphere:{v:Float32Array;norm:Float32Array;indices:Uint16Array}|undefined;
  while(pos<bytes.length){
    const [kind,n,count,mode]=take(Uint16Array,4);
    if(kind===99){shadow.push(take(Uint8Array,n));continue;}
    const pigment=take(Uint8Array,kind<3?n*3:3);
    const mat=mode?take(Float32Array,12):undefined;
    const data=mode===2?sphere!:{v:xyz(take(Int16Array,n*3),n,12000),norm:xyz(take(Int8Array,n*3),n,127),
      indices:new Uint16Array(xyz(take(Int16Array,count),count/3,1))};
    if(mode===1)sphere=data;
    if(!mat){models.push({kind,n,pigment,...data});continue;}
    const v=new Float32Array(n*3),norm=new Float32Array(n*3);
    const scale=[0,1,2].map(j=>mat[j]**2+mat[j+4]**2+mat[j+8]**2);
    for(let i=0;i<v.length;i+=3){
      for(let j=0;j<3;j++){
        const r=j*4;
        v[i+j]=mat[r]*data.v[i]+mat[r+1]*data.v[i+1]+mat[r+2]*data.v[i+2]+mat[r+3];
        norm[i+j]=mat[r]*data.norm[i]/scale[0]+mat[r+1]*data.norm[i+1]/scale[1]+mat[r+2]*data.norm[i+2]/scale[2];
      }
      const length=Math.hypot(norm[i],norm[i+1],norm[i+2]);
      for(let j=0;j<3;j++)norm[i+j]/=length;
    }
    models.push({kind,n,pigment,v,norm,indices:data.indices});
  }
  return {models,shadow};
}

function bindArm(v:Float32Array):Arm {
  // Sample round sockets in model space, not the projected silhouette.
  let x=0,y=0,lo=3,hits=0;
  for(let i=0;i<v.length;i+=3){
    if(v[i+2]>.16){x+=v[i];y+=v[i+1];hits++;}
    lo=Math.min(lo,v[i+2]);
  }
  x/=hits;y/=hits;
  const socket=[x,y,.105], length=socket[2]-lo-.101;
  return {front:y<0,side:Math.sign(x),socket,length,cap:[],
    bind:Array.from({length:16},(_,k)=>project(x,y,socket[2]-length*k/15))};
}

const {models,shadow}=unpack();
const linear=Array.from({length:256},(_,i)=>i<=10?i/3294.6:((i/255+.055)/1.055)**2.4);
const srgb=(x:number)=>sat(x<.00313?12.92*x:1.055*x**(1/2.4)-.055);
const source=[B[8]-.511,B[9]-.681,B[10]+.523];
const light=source.map(n=>n/Math.hypot(...source));

export function createModel(color:string,ornament:number):Mesh[]{
  const base=[0,2,4].map(i=>parseInt(color.slice(i,i+2),16)/255);
  return models.filter(m=>m.kind<3 || m.kind===ornament+2).map(({kind,n,pigment,v,norm,indices})=>{
    const arm=kind===1?bindArm(v):undefined;
    // position, normal, editor pigment, first joint and next joint's weight
    const vertices=new Float32Array(n*11);
    for(let i=0,t=0,j=0;i<n;i++,t+=3,j+=11){
      const p=project(v[t],v[t+1],v[t+2]);
      const x=norm[t],y=norm[t+1],z=norm[t+2],normal=transform(B,[x,y,z],0);
      vertices.set(p,j);vertices.set(normal,j+3);
      if(arm){
        const u=sat((arm.socket[2]-v[t+2])/arm.length)*15;
        vertices[j+9]=Math.min(14,Math.floor(u));vertices[j+10]=u-vertices[j+9];
        if(u===15)arm.cap.push(p.map((a,k)=>a-arm.bind[15][k]));
      }
      const key=Math.max(0,-.511*x-.681*y+.523*z),fill=Math.max(0,.827*x-.53*y+.188*z);
      const rim=Math.max(0,.215*x+.735*y+.644*z),wrap=Math.max(0,-.501*y-.865*z);
      const side=(1-sat(normal[2]))**2.55;
      const shade=kind===0 && ornament ? 1-shadow[ornament-1][i]/255 : 1;
      const tone=(pigment[i]*.33+pigment[n+i]*.42+pigment[2*n+i]*.25-127)/110;
      const power=(arm?.55:.69)+(arm?.45:.31)*(.39+.62*key+.43*fill+.95*rim+.25*wrap);
      for(let k=0;k<3;k++){
        if(kind===2){vertices[j+6+k]=pigment[k*n+i]/255;continue;}
        if(kind>=3){
          const gloss=.16*Math.max(0,light[0]*x+light[1]*y+light[2]*z)**23;
          vertices[j+6+k]=srgb(.98*(linear[pigment[k]]*(.34+.92*key+.61*fill+1.5*rim+.36*wrap)+gloss));
          continue;
        }
        const a=base[k];
        const rgb=color==="6068DE" ? pigment[k*n+i] : 255*(a*sat(1+tone*.94)+(1-a)*Math.min(.94,sat(tone))*.78)*(arm?.94:1);
        const edge=color==="6068DE" ? (arm?[.14,.12,.15][k]:k===0?.37:.31) : (arm?.055+.08*a:.12+.12*a);
        vertices[j+6+k]=srgb(shade*(power*linear[Math.round(rgb)]+edge*side*(arm?.55:.69)));
      }
    }
    return {kind,vertices,indices,arm,left:v[0]<0};
  });
}
