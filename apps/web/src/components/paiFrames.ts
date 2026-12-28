import { inflateSync } from "fflate";

// PMA1 and PMO1 share a little-endian offset table. Each block is raw
// DEFLATE, so seeking never decodes a preceding frame or a whole atlas.
class Pack {
  readonly width: number;
  readonly height: number;
  readonly count: number;
  readonly view: DataView;
  private readonly directory: number;
  constructor(bytes: ArrayBuffer, ornament = false) {
    const view = this.view = new DataView(bytes);
    this.width = view.getUint16(4,true);
    this.height = view.getUint16(6,true);
    this.count = view.getUint16(8,true);
    this.directory = ornament ? 1040 : 16;
    if (view.getUint32(0) !== (ornament ? 0x504d4f31 : 0x504d4131) ||
        !this.count || !this.width || !this.height || this.width*this.height > 65536 ||
        this.offset(0) !== this.directory+4*(this.count+1) || this.offset(this.count) !== bytes.byteLength)
      throw Error("Invalid motion pack");
  }

  offset(index: number) {
    return this.view.getUint32(this.directory+4*index,true);
  }

  unpack(index: number, out: Uint8Array, skip = 0) {
    const start = this.offset(index)+skip;
    if (index >= this.count || start >= this.offset(index+1)) throw Error("Missing frame");
    const source = new Uint8Array(this.view.buffer,start,this.offset(index+1)-start);
    if (inflateSync(source,{out}).length !== out.length) throw Error("Incomplete frame");
  }
}

const linear = Float32Array.from({length:256},(_,i)=>{
  const c = i/255;
  return c <= .04045 ? c/12.92 : ((c+.055)/1.055)**2.4;
});
const display = Uint8Array.from({length:8193},(_,i)=>{
  const c = i/8192;
  return Math.round(255*(c <= .0031308 ? 12.92*c : 1.055*c**(1/2.4)-.055));
});

class Ornament extends Pack {
  readonly indices: Uint8Array;
  private readonly palette = new Float32Array(1024);

  constructor(bytes: ArrayBuffer) {
    super(bytes,true);
    this.indices = new Uint8Array(2*this.width*this.height);
    for (let j=0;j<1024;j+=4) {
      const alpha = this.view.getUint8(16+j+3)/255;
      for (let k=0;k<3;k++) this.palette[j+k] = linear[this.view.getUint8(16+j+k)]*alpha;
      this.palette[j+3] = alpha;
    }
  }

  // Interpolate both sides in premultiplied linear light, including alpha.
  sample(u: number, v: number, visibility: number, pair: Float32Array) {
    const x = u*this.width-.5, y = v*this.height-.5;
    if (x<0 || y<0 || x>=this.width-1 || y>=this.height-1) { pair.fill(0); return; }
    const dx = x-(x|0), dy = y-(y|0);
    let at = (y|0)*this.width+(x|0);
    const ids = this.indices, p = this.palette;
    for (let i=0;i<8;i+=4,at+=this.width*this.height) {
      const a=4*ids[at], b=4*ids[at+1], c=4*ids[at+this.width], d=4*ids[at+this.width+1];
      for (let k=0;k<4;k++) pair[i+k] = visibility*((p[a+k]*(1-dx)+p[b+k]*dx)*(1-dy)+(p[c+k]*(1-dx)+p[d+k]*dx)*dy);
    }
  }
}

export class PaiFrames extends Pack {
  private readonly data: Uint8Array;
  private readonly art?: Ornament;
  private readonly swap: boolean;
  private readonly rgb: number[];
  private readonly pair = new Float32Array(8);

  constructor(bytes: ArrayBuffer, color: string, id: string, patch?: ArrayBuffer) {
    super(bytes);
    if (id !== "0" && !patch) throw Error("Missing ornament");
    this.art = patch ? new Ornament(patch) : undefined;
    this.data = new Uint8Array(this.width*this.height*8);
    this.rgb = [0,2,4].map(i=>parseInt(color.slice(i,i+2),16));
    this.swap = !!this.art && Number(id) === this.view.getUint8(11);
  }

  frame(index: number, dst: Uint8ClampedArray): number {
    const {width,height,view,data,art,pair,rgb,swap} = this;
    const header = this.offset(index), n = width*height;
    const delay = view.getUint16(header,true);
    if (!delay || dst.length !== n*4) throw Error("Invalid frame");
    this.unpack(index,data,32);
    for (let i=1;i<data.length;i++) data[i] += data[i-1];
    art?.unpack(view.getUint16(header+4,true),art.indices);
    const visibility = view.getUint16(header+6,true)/65535;
    const [a,b,c,d,e,f] = Array.from({length:6},(_,i)=>view.getFloat32(header+8+4*i,true));
    const scale = view.getUint8(10);
    for (let y=0,i=0;y<height;y++) {
      for (let x=0;x<width;x++,i++) {
        if (art) art.sample(a*x+b*y+c,d*x+e*y+f,visibility,pair);
        const body = data[2*n+i]/255, fixed = data[6*n+i]/255, front = pair[7];
        const alpha = 1-(1-front)*(1-fixed)*(1-body)*(1-pair[3]);
        const j = 4*i;
        dst[j+3] = Math.round(255*alpha);
        if (!dst[j+3]) { dst[j]=dst[j+1]=dst[j+2]=0; continue; }
        // The mask identifies the screen. Swap the two top layers there,
        // never multiply rim coverage by the screen alpha a second time.
        const panel = swap && data[7*n+i] > 0;
        const lower = (1-front)*(1-fixed), fg = panel ? 1-fixed : 1;
        const keep = scale*fixed*(panel ? 1 : 1-front);
        for (let k=0;k<3;k++) {
          const tint = Math.min(255,((rgb[k]*data[i]+64)>>7)+data[n+i]);
          const base = linear[tint]*body + pair[k]*(1-body);
          const value = base*lower + keep*linear[data[(3+k)*n+i]] + fg*pair[k+4];
          dst[j+k] = display[Math.min(8192,Math.round(8192*value/alpha))];
        }
      }
    }
    return delay;
  }
}
