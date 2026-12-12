import fragmentSource from "../../../../packages/soft-avatars/avatar.frag.glsl?raw";
import type { SoftAvatar } from "../api/avatars";

export type AvatarState = 0 | 1 | 2 | 3 | 4 | 5;
type TargetOptions = { avatar: SoftAvatar; state: AvatarState; picker?: boolean };
type Target = TargetOptions & {
  canvas: HTMLCanvasElement;
  element: HTMLElement;
  visible: boolean;
  size: number;
  ready: boolean;
  lastFrame: number;
  notify: (ready: boolean) => void;
};

const vertexSource = "attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }";
const names = ["res", "time", "shape", "wide", "tall", "irr", "st", "tint", "shadowTint", "accentTint", "blushTint"] as const;
type Uniforms = Record<typeof names[number], WebGLUniformLocation | null>;
const rgb = (hex: string) => [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255);
export function avatarRenderSize(cssSize: number, dpr: number, picker = false): number {
  const pixels = Math.ceil(cssSize * Math.min(2, Math.max(1, dpr)));
  if (picker || pixels <= 128) return 128;
  return pixels <= 256 ? 256 : pixels <= 384 ? 384 : 512;
}

// The visible canvases are ordinary 2D canvases. A single detached, transparent
// WebGL surface is reused for every avatar; static Avatar never touches this class.
export class SoftAvatarRenderer {
  private targets = new Map<HTMLElement, Target>();
  private canvas?: HTMLCanvasElement;
  private gl?: WebGLRenderingContext;
  private program?: WebGLProgram;
  private buffer?: WebGLBuffer;
  private uniforms?: Uniforms;
  private unavailable = false;
  private lost = false;
  private raf?: number;
  private intersection?: IntersectionObserver;
  private resize?: ResizeObserver;
  private motion?: MediaQueryList;
  private pickerCursor = 0;

  register(canvas: HTMLCanvasElement, element: HTMLElement, options: TargetOptions, notify: Target["notify"]) {
    if (!this.targets.size) this.observe();
    const target: Target = {...options, canvas, element, notify, visible: !this.intersection, size: 0, ready: false, lastFrame: -Infinity};
    this.targets.set(element, target);
    this.measure(target);
    this.intersection?.observe(element);
    this.resize?.observe(element);
    this.schedule();
    return {
      update: (next: TargetOptions) => {
        if (target.avatar !== next.avatar) this.setReady(target, false);
        if (target.avatar !== next.avatar || target.state !== next.state) target.lastFrame = -Infinity;
        Object.assign(target, next);
        this.schedule();
      },
      dispose: () => {
        this.intersection?.unobserve(element);
        this.resize?.unobserve(element);
        this.targets.delete(element);
        if (!this.targets.size) this.unobserve();
        this.schedule();
      },
    };
  }

  private observe() {
    this.motion = window.matchMedia?.("(prefers-reduced-motion: reduce)");
    this.motion?.addEventListener("change", this.environmentChanged);
    document.addEventListener("visibilitychange", this.environmentChanged);
    window.addEventListener("resize", this.measureAll);
    if (typeof IntersectionObserver !== "undefined") this.intersection = new IntersectionObserver(entries => {
      for (const entry of entries) {
        const target = this.targets.get(entry.target as HTMLElement);
        if (target) target.visible = entry.isIntersecting;
      }
      this.schedule();
    });
    if (typeof ResizeObserver !== "undefined") this.resize = new ResizeObserver(entries => {
      for (const entry of entries) {
        const target = this.targets.get(entry.target as HTMLElement);
        if (target) this.measure(target);
      }
      this.schedule();
    });
  }
  private unobserve() {
    this.intersection?.disconnect();
    this.resize?.disconnect();
    this.intersection = this.resize = undefined;
    this.motion?.removeEventListener("change", this.environmentChanged);
    this.motion = undefined;
    document.removeEventListener("visibilitychange", this.environmentChanged);
    window.removeEventListener("resize", this.measureAll);
  }
  private measure(target: Target) {
    const {width, height} = target.element.getBoundingClientRect();
    target.size = width && height ? avatarRenderSize(Math.min(width, height), window.devicePixelRatio || 1, target.picker) : 0;
  }
  private measureAll = () => {
    this.targets.forEach(target => this.measure(target));
    this.schedule();
  };
  private environmentChanged = () => {
    if (this.motion?.matches) this.fallback();
    this.schedule();
  };
  private setReady(target: Target, ready: boolean) {
    if (target.ready !== ready) {
      target.ready = ready;
      target.notify(ready);
    }
  }
  private fallback() { this.targets.forEach(target => this.setReady(target, false)); }
  private eligible(target: Target) { return target.visible && target.size > 0; }
  private schedule() {
    const active = !this.unavailable && !this.lost && !this.motion?.matches && !document.hidden &&
      [...this.targets.values()].some(target => this.eligible(target));
    if (!active && this.raf !== undefined) { cancelAnimationFrame(this.raf); this.raf = undefined; }
    if (active && this.raf === undefined) this.raf = requestAnimationFrame(this.frame);
  }

  private compile(gl: WebGLRenderingContext, type: number, source: string) {
    const shader = gl.createShader(type);
    if (!shader) throw Error("Shader unavailable");
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
      gl.deleteShader(shader);
      throw Error("Shader unavailable");
    }
    return shader;
  }
  private initialize(): boolean {
    if (this.program) return true;
    try {
      if (!this.canvas) {
        this.canvas = document.createElement("canvas");
        this.canvas.addEventListener("webglcontextlost", event => {
          event.preventDefault();
          this.lost = true;
          this.program = this.buffer = this.uniforms = undefined;
          this.fallback();
          this.schedule();
        });
        this.canvas.addEventListener("webglcontextrestored", () => {
          this.lost = false;
          this.unavailable = false;
          this.schedule(); // rebuild on the existing context before the next frame
        });
        this.gl = this.canvas.getContext("webgl", {
          alpha: true, premultipliedAlpha: false, preserveDrawingBuffer: true, antialias: true,
        }) ?? undefined;
      }
      const gl = this.gl;
      if (!gl) throw Error("WebGL unavailable");
      const vertex = this.compile(gl, gl.VERTEX_SHADER, vertexSource);
      const fragment = this.compile(gl, gl.FRAGMENT_SHADER, fragmentSource);
      const program = gl.createProgram();
      if (!program) throw Error("Program unavailable");
      gl.attachShader(program, vertex); gl.attachShader(program, fragment);
      gl.linkProgram(program);
      gl.deleteShader(vertex); gl.deleteShader(fragment);
      if (!gl.getProgramParameter(program, gl.LINK_STATUS)) { gl.deleteProgram(program); throw Error("Program unavailable"); }
      const buffer = gl.createBuffer();
      if (!buffer) { gl.deleteProgram(program); throw Error("Buffer unavailable"); }
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
      gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1,-1, 1,-1, -1,1, 1,1]), gl.STATIC_DRAW);
      gl.useProgram(program);
      const pos = gl.getAttribLocation(program, "pos");
      gl.enableVertexAttribArray(pos);
      gl.vertexAttribPointer(pos, 2, gl.FLOAT, false, 0, 0);
      this.uniforms = Object.fromEntries(names.map(name => [name, gl.getUniformLocation(program, name)])) as Uniforms;
      this.program = program; this.buffer = buffer;
      return true;
    } catch {
      this.unavailable = true;
      this.fallback();
      return false;
    }
  }

  private draw(target: Target, timestamp: number) {
    const gl = this.gl!, surface = this.canvas!, u = this.uniforms!, size = target.size;
    const ctx = target.canvas.getContext("2d");
    if (!ctx) return;
    if (surface.width !== size || surface.height !== size) { surface.width = size; surface.height = size; }
    if (target.canvas.width !== size || target.canvas.height !== size) { target.canvas.width = size; target.canvas.height = size; }
    const a = target.avatar;
    gl.viewport(0, 0, size, size);
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.useProgram(this.program!);
    gl.bindBuffer(gl.ARRAY_BUFFER, this.buffer!);
    gl.uniform2f(u.res, size, size);
    gl.uniform1f(u.time, timestamp / 1000 + a.shape * 0.73);
    gl.uniform1f(u.shape, a.shape); gl.uniform1f(u.wide, a.width); gl.uniform1f(u.tall, a.height);
    gl.uniform1f(u.irr, a.irregular); gl.uniform1f(u.st, target.state);
    gl.uniform3fv(u.tint, rgb(a.color)); gl.uniform3fv(u.shadowTint, rgb(a.shadow));
    gl.uniform3fv(u.accentTint, rgb(a.accent)); gl.uniform3fv(u.blushTint, rgb(a.blush));
    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
    if (gl.isContextLost()) return;
    // Snapshot synchronously before drawing a different avatar into the surface.
    ctx.clearRect(0, 0, size, size);
    ctx.drawImage(surface, 0, 0);
    target.lastFrame = timestamp;
    this.setReady(target, true);
  }
  private frame = (timestamp: number) => {
    this.raf = undefined;
    if (document.hidden || this.motion?.matches || this.lost || this.unavailable) return;
    if (!this.initialize()) return;
    try {
      const visible = [...this.targets.values()].filter(target => this.eligible(target));
      const start = performance.now();
      for (const target of visible) if (!target.picker) this.draw(target, timestamp);
      const picker = visible.filter(target => target.picker);
      // Round-robin budget, max 30fps per tile. On slower GPUs every tile
      // still has a PNG immediately and gets its fair share of the animation.
      for (let i = 0; i < picker.length; i++) {
        const index = this.pickerCursor % picker.length;
        this.pickerCursor++;
        const target = picker[index];
        if (timestamp - target.lastFrame >= 1000 / 30) this.draw(target, timestamp);
        if (performance.now() - start >= 9) break;
      }
    } catch {
      this.unavailable = true;
      this.fallback();
    }
    this.schedule();
  };
}

export const softAvatarRenderer = new SoftAvatarRenderer();
