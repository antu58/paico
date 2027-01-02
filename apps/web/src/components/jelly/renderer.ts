import {createModel,type Mesh} from "./model";
import {keyboard} from "./keyboard";
import {poseRig} from "./rig";
import {stageSize,stageSpan} from "./matrix";
import type {Pose} from "./motion";

// Static mesh and pigment; the only per-frame upload is the joint palette.
const vertex=`
attribute vec3 position,normal,pigment;
attribute vec2 skin;
uniform vec4 bones[48];
uniform vec2 eye;
uniform vec3 shadow;
varying vec3 color,N;
void main(){
  int i=int(skin.x)*3;
  vec4 a=mix(bones[i],bones[i+3],skin.y);
  vec4 b=mix(bones[i+1],bones[i+4],skin.y);
  vec4 c=mix(bones[i+2],bones[i+5],skin.y);
  vec4 rest=vec4(position,1.);
  vec3 p=vec3(dot(a,rest),dot(b,rest),dot(c,rest));
  float dx=position.x-eye.x;
  p.y+=eye.y*dx*dx;
  gl_Position=vec4(p.xy*(2./${stageSpan}),-p.z*.2,1.);
  N=vec3(dot(a.xyz,normal),dot(b.xyz,normal),dot(c.xyz,normal));
  vec2 d=position.xy-shadow.xy;
  color=pigment*(1.-shadow.z*exp(-37.*dot(d,d))*vec3(.83,.78,.32));
}`;
const fragment=`
precision mediump float;
varying vec3 color,N;
uniform float bell;
void main(){
  vec3 n=normalize(N);
  float edge=pow(1.-clamp(n.z,0.,1.),3.);
  float key=max(0.,dot(n,normalize(vec3(-.46,.68,.72))));
  float gloss=.12*pow(key,12.)+.25*pow(key,72.);
  float blue=pow(max(0.,dot(n,normalize(vec3(.82,.5,.34)))),9.);
  gl_FragColor=vec4(color+bell*(gloss*vec3(.98,1.,1.)+blue*vec3(.033,.064,.09)+edge*vec3(.02,.018,.05)),1.);
}`;

export function createRenderer(canvas:HTMLCanvasElement,color:string,ornament:number){
  const gl=canvas.getContext("webgl",{alpha:true,antialias:true,preserveDrawingBuffer:true,
    powerPreference:"low-power",failIfMajorPerformanceCaveat:true});
  if(!gl)throw Error("WebGL unavailable");
  const program=gl.createProgram();
  if(!program)throw Error("Portrait shader unavailable");
  const buffers=new Map<Mesh,{vb:WebGLBuffer;ib:WebGLBuffer}>();
  function dispose(){
    buffers.forEach(({vb,ib})=>{gl!.deleteBuffer(vb);gl!.deleteBuffer(ib);});
    buffers.clear();gl!.deleteProgram(program);
  }
  try {
    for(const [type,source] of [[gl.VERTEX_SHADER,vertex],[gl.FRAGMENT_SHADER,fragment]] as const){
      const shader=gl.createShader(type);
      if(!shader)throw Error("Portrait shader unavailable");
      gl.shaderSource(shader,source);gl.compileShader(shader);
      gl.attachShader(program,shader);gl.deleteShader(shader);
    }
    gl.linkProgram(program);
    if(!gl.getProgramParameter(program,gl.LINK_STATUS))throw Error("Unsupported portrait shader");
    gl.useProgram(program);gl.enable(gl.DEPTH_TEST);gl.depthFunc(gl.LEQUAL);
    const attrs=["position","normal","pigment","skin"].map(key=>gl.getAttribLocation(program,key));
    for(const attr of attrs)gl.enableVertexAttribArray(attr);
    const [bones,bell,eye,shadow]=["bones[0]","bell","eye","shadow"].map(key=>gl.getUniformLocation(program,key));
    const parts=createModel(color,ornament);
    for(const part of [...parts,...keyboard]){
      const vb=gl.createBuffer(),ib=gl.createBuffer();
      if(!vb || !ib)throw Error("Insufficient portrait buffers");
      buffers.set(part,{vb,ib});
      gl.bindBuffer(gl.ARRAY_BUFFER,vb);gl.bufferData(gl.ARRAY_BUFFER,part.vertices,gl.STATIC_DRAW);
      gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER,ib);gl.bufferData(gl.ELEMENT_ARRAY_BUFFER,part.indices,gl.STATIC_DRAW);
    }
    const palette=new Float32Array(48*4);
    const root=palette.subarray(0,12);
    if(gl.getError()!==gl.NO_ERROR)throw Error("Portrait setup failed");
    return {dispose,draw(pose:Pose){
      const size=Math.round(stageSize*Math.min(3,Math.max(2,window.devicePixelRatio)));
      if(canvas.width!==size)canvas.width=canvas.height=size;
      gl.viewport(0,0,size,size);
      gl.clear(gl.COLOR_BUFFER_BIT|gl.DEPTH_BUFFER_BIT);
      poseRig(parts,ornament,pose,(part,joints,curve,shade)=>{
        const {vb,ib}=buffers.get(part)!;
        gl.bindBuffer(gl.ARRAY_BUFFER,vb);gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER,ib);
        for(let k=0;k<4;k++)gl.vertexAttribPointer(attrs[k],k===3?2:3,gl.FLOAT,false,44,12*k);
        for(let i=0;i<joints.length;i++)palette.set(joints[i],i*12);
        gl.uniform4fv(bones,joints.length===1?root:palette);
        gl.uniform1f(bell,part.kind===0?1:0);
        gl.uniform2f(eye,curve?.[0]??0,curve?.[1]??0);
        gl.uniform3f(shadow,shade?.[0]??0,shade?.[1]??0,shade?.[2]??0);
        gl.drawElements(gl.TRIANGLES,part.indices.length,gl.UNSIGNED_SHORT,0);
      });
    }};
  } catch(error) {dispose();throw error;}
}
