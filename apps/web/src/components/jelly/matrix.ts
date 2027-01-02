// Affine 3x4 matrices in projected E camera axes. The rig is independent of
// the user's drag; child transforms multiply in parent space.
const {sin,cos,PI}=Math;
export type Matrix=number[];
export const mix=(a:number,b:number,t:number)=>a+(b-a)*t;
export const sat=(v:number)=>Math.max(0,Math.min(1,v));
export function step(a:number,b:number,x:number) {
  const t=sat((x-a)/(b-a));
  return t*t*(3-2*t);
}

export function matrix(x=0,y=0,z=0,rx=0,ry=0,rz=0,sx=1,sy=1,sz=1):Matrix {
  const a=cos(rx),b=sin(rx),c=cos(ry),d=sin(ry),e=cos(rz),f=sin(rz);
  return [c*e*sx,(b*d*e-a*f)*sy,(a*d*e+b*f)*sz,x,
    c*f*sx,(b*d*f+a*e)*sy,(a*d*f-b*e)*sz,y,-d*sx,b*c*sy,a*c*sz,z];
}
export function join(m:Matrix,n:Matrix):Matrix {
  const v=[];
  for(let i=0;i<12;i+=4)for(let j=0;j<4;j++)
    v[i+j]=m[i]*n[j]+m[i+1]*n[j+4]+m[i+2]*n[j+8]+(j===3?m[i+3]:0);
  return v;
}
export const pivot=(m:Matrix,x:number,y:number,z:number)=>join(matrix(x,y,z),join(m,matrix(-x,-y,-z)));
export const transform=(m:Matrix,v:number[],w=1)=>[0,4,8].map(i=>m[i]*v[0]+m[i+1]*v[1]+m[i+2]*v[2]+w*m[i+3]);
export const unrotate=(m:Matrix,v:number[],w=1)=>[0,1,2].map(i=>m[i]*(v[0]-w*m[3])+m[i+4]*(v[1]-w*m[7])+m[i+8]*(v[2]-w*m[11]));
export const plus=(p:number[],q:number[],s=1)=>p.map((v,i)=>v+q[i]*s);

const yaw=-33*PI/180,tilt=-16*PI/180;
const view=(a:number,b:number)=>[cos(a),sin(a),0,0,
  -sin(a)*sin(b),cos(a)*sin(b),cos(b),0,
  sin(a)*cos(b),-cos(a)*cos(b),sin(b),0];
export const B=view(yaw,tilt);
export const Bt=[B[0],B[4],B[8],0,B[1],B[5],B[9],0,B[2],B[6],B[10],0];
export const down=[B[2],B[6],B[10]];
const center=[-4.26439142227,-6.56658744812,-1.71803295612].map((v,i)=>v-8*B[8+i]);
export const project=(x:number,y:number,z:number)=>plus(transform(B,plus([x,y,z],center,-1)),[0,.084,.07]);

// Match the live stage, not the enlargement used by compact list avatars.
export const stageSize=92, stageSpan=4.2;
export function portraitPhotoWidth(ornament:number,camera?:{yaw:number;tilt:number}) {
  let span=2.4729169819062413; // editor.html: E camera
  if (ornament===1 && camera) {
    // Only the headphone stars can expand the editor frame. Project their five
    // tips (the opposite cup mirrors X and Y) without loading the mesh on fallback.
    const tips=[[.053,-.195],[-.116,0],[.134,-.053],[-.102,-.159],[.031,.062]];
    const m=view(camera.yaw*PI/180,camera.tilt*PI/180);
    const reach=(i:number)=>Math.max(...tips.map(([y,z])=>Math.abs(1.269*m[i]+y*m[i+1])+Math.abs(z*m[i+2])));
    span=Math.max(span,2*Math.max(reach(0),reach(4))+.018);
  }
  return span*stageSize/stageSpan;
}

// The editor orbits the bell centre for user shots. Our vertices are already
// projected into camera E, so apply just the relative rotation, by the short arc.
const orbit=project(0,0,.5066944232811641/cos(tilt));
export function photoView(camera:{yaw:number;tilt:number},amount:number) {
  const delta=camera.yaw*PI/180-yaw;
  const saved=view(yaw+Math.atan2(sin(delta),cos(delta))*amount,mix(tilt,camera.tilt*PI/180,amount));
  return pivot(join(saved,Bt),orbit[0],orbit[1],orbit[2]);
}
