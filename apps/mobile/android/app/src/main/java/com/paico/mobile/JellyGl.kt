package com.paico.mobile

import android.graphics.SurfaceTexture
import android.opengl.EGL14.*
import android.opengl.EGLConfig
import android.opengl.GLES30.*
import java.nio.ByteBuffer
import java.nio.ByteOrder

/** Private to the portrait render thread. One depth buffer for the character and keys.
 * Vertex and element buffers never change; only pose uniforms cross the driver per frame. */
internal class JellyGl : AutoCloseable {
    private var display = EGL_NO_DISPLAY
    private var context = EGL_NO_CONTEXT
    private var surface = EGL_NO_SURFACE
    private var program = 0
    private lateinit var buffers: IntArray
    private var body = 0
    private var deck = 0
    private var eyes = 0
    private var pose = 0
    private var key = 0
    private var bones = 0
    private var kind = 0

    fun open(texture: SurfaceTexture, scene: JellyScene) {
        display = eglGetDisplay(EGL_DEFAULT_DISPLAY)
        check(display != EGL_NO_DISPLAY && eglInitialize(display, null, 0, null, 0))
        val configs = arrayOfNulls<EGLConfig>(1)
        val count = IntArray(1)
        fun choose(samples: Int) = eglChooseConfig(display, intArrayOf(
            EGL_RENDERABLE_TYPE, 0x40, // EGL_OPENGL_ES3_BIT_KHR
            EGL_SURFACE_TYPE, EGL_WINDOW_BIT, EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8,
            EGL_ALPHA_SIZE, 8, EGL_DEPTH_SIZE, 16, EGL_SAMPLES, samples, EGL_NONE
        ), 0, configs, 0, 1, count, 0) && count[0] == 1
        check(choose(4) || choose(0))
        val config = checkNotNull(configs[0])
        context = eglCreateContext(display, config, EGL_NO_CONTEXT, intArrayOf(EGL_CONTEXT_CLIENT_VERSION, 3, EGL_NONE), 0)
        check(context != EGL_NO_CONTEXT)
        surface = eglCreateWindowSurface(display, config, texture, intArrayOf(EGL_NONE), 0)
        check(surface != EGL_NO_SURFACE && eglMakeCurrent(display, surface, surface, context))
        program = glCreateProgram()
        val ok = IntArray(1)
        fun shader(type: Int, code: String) {
            val id = glCreateShader(type)
            glShaderSource(id, code.trimIndent())
            glCompileShader(id)
            glGetShaderiv(id, GL_COMPILE_STATUS, ok, 0)
            check(ok[0] != 0) { "Shader $type" }
            glAttachShader(program, id)
            glDeleteShader(id)
        }
        shader(GL_VERTEX_SHADER, vertex)
        shader(GL_FRAGMENT_SHADER, fragment)
        glLinkProgram(program)
        glGetProgramiv(program, GL_LINK_STATUS, ok, 0)
        check(ok[0] != 0) { "Link" }
        glUseProgram(program)
        glEnable(GL_DEPTH_TEST)
        glDepthFunc(GL_LEQUAL)
        glClearColor(0f,0f,0f,0f)
        fun slot(name: String) = glGetUniformLocation(program, name).also { check(it >= 0) { name } }
        body = slot("body")
        deck = slot("deck")
        eyes = slot("eyes")
        pose = slot("pose")
        key = slot("keys")
        bones = slot("bones[0]")
        kind = slot("kind")
        val rgb = scene.look.rgb
        glUniform4f(slot("base"), (rgb shr 16) / 255f, ((rgb shr 8) and 255) / 255f,
            (rgb and 255) / 255f, if (rgb == 0x6068DE) 1f else 0f)
        buffers = IntArray(scene.meshes.size * 2)
        glGenBuffers(buffers.size, buffers, 0)
        scene.meshes.forEachIndexed { i, mesh ->
            val v = ByteBuffer.allocateDirect(mesh.vertices.size * 4).order(ByteOrder.nativeOrder()).asFloatBuffer()
            v.put(mesh.vertices).rewind()
            val t = ByteBuffer.allocateDirect(mesh.indices.size * 2).order(ByteOrder.nativeOrder()).asShortBuffer()
            t.put(mesh.indices).rewind()
            glBindBuffer(GL_ARRAY_BUFFER, buffers[2*i])
            glBufferData(GL_ARRAY_BUFFER, v.capacity()*4, v, GL_STATIC_DRAW)
            glBindBuffer(GL_ELEMENT_ARRAY_BUFFER, buffers[2*i+1])
            glBufferData(GL_ELEMENT_ARRAY_BUFFER, t.capacity()*2, t, GL_STATIC_DRAW)
        }
        for (a in 0..3) glEnableVertexAttribArray(a)
        check(glGetError() == GL_NO_ERROR) { "Upload" }
    }

    fun size(width: Int, height: Int, diameter: Float) {
        glViewport(0,0,width,height)
        glUniform2f(glGetUniformLocation(program, "scale"),
            2 * diameter / (CHAT_PORTRAIT_SPAN * width), 2 * diameter / (CHAT_PORTRAIT_SPAN * height))
    }

    fun render(scene: JellyScene, f: JellyTimeline) {
        scene.animate(f)
        glClear(GL_COLOR_BUFFER_BIT or GL_DEPTH_BUFFER_BIT)
        glUniformMatrix4fv(body, 1, false, scene.body.array(), 0)
        glUniformMatrix4fv(deck, 1, false, scene.deck.array(), 0)
        glUniform4f(eyes, f.eyeX, f.eyeY, f.blink, f.wake)
        glUniform4f(pose, f.wobble, f.work, f.typing.show, TRAVEL)
        glUniform4f(key, f.typing.left.press, f.typing.right.press, f.typing.left.fall, f.typing.right.fall)
        scene.meshes.forEachIndexed { i, mesh ->
            if (mesh.kind == KEYBOARD && f.typing.show == 0f) return@forEachIndexed
            glUniform1i(kind, mesh.kind)
            mesh.arm?.let { glUniformMatrix4fv(bones, 16, false, it.bones, 0) }
            glBindBuffer(GL_ARRAY_BUFFER, buffers[2*i])
            glBindBuffer(GL_ELEMENT_ARRAY_BUFFER, buffers[2*i+1])
            for (a in 0..3) glVertexAttribPointer(a, if (a == 3) 2 else 3, GL_FLOAT, false, JellyMesh.stride*4, a*12)
            glDrawElements(GL_TRIANGLES, mesh.indices.size, GL_UNSIGNED_SHORT, 0)
        }
        check(glGetError() == GL_NO_ERROR && eglSwapBuffers(display, surface)) { "Swap" }
    }

    override fun close() {
        if (display == EGL_NO_DISPLAY) return
        eglMakeCurrent(display, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT)
        if (surface != EGL_NO_SURFACE) eglDestroySurface(display, surface)
        // All programs, buffers and shaders are private to this one context.
        if (context != EGL_NO_CONTEXT) eglDestroyContext(display, context)
        eglTerminate(display)
        eglReleaseThread()
        display = EGL_NO_DISPLAY
    }
}

private const val vertex = """
    #version 300 es
    layout(location=0) in vec3 pos;
    layout(location=1) in vec3 normal;
    layout(location=2) in vec3 pigment;
    layout(location=3) in vec2 bindData;
    uniform mat4 body, deck, bones[16];
    uniform vec2 scale;
    uniform vec4 eyes, pose, base, keys;
    uniform int kind;
    out vec3 N, color;

    vec3 linearRGB(vec3 c) {
        return mix(c/12.92,pow((c+.055)/1.055,vec3(2.4)),greaterThan(c,vec3(.04045)));
    }
    vec3 srgb(vec3 c) {
        return mix(c*12.92,1.055*pow(c,vec3(1./2.4))-.055,greaterThan(c,vec3(.00313)));
    }
    void main() {
        vec3 p=pos,n=normalize(normal);
        if(kind==1) {
            int k=min(int(bindData.y),14);
            float u=bindData.y-float(k);
            mat4 joint=bones[k]*(1.-u)+bones[k+1]*u;
            p=(joint*vec4(p,1.)).xyz;
            n=mat3(joint)*n;
        } else if(kind==2) {
            float x=pos.x-sign(pos.x)*.304;
            p.x+=eyes.x+x*(.14*eyes.z+.12*eyes.w);
            p.z+=eyes.y+(pos.z-.585)*(-.86*eyes.z+.16*eyes.w)+eyes.z*2.9*x*x;
            p.y-=.017*eyes.z+.038*pose.y+max(0.,-eyes.x)*.48;
        } else if(kind==11) {
            p.z-=abs(bindData.y)*pose.w*(bindData.y<0.?keys.x:keys.y);
            vec2 delta=vec2(abs(p.x)-.307,p.y);
            float shadow=bindData.x*(.28+.24*(p.x<0.?keys.z:keys.w))*exp(-37.*dot(delta,delta));
            color=pigment*(1.-shadow*vec3(.83,.78,.32));
            vec3 v=(deck*vec4(p*pose.z,1.)).xyz;
            gl_Position=vec4(v.xy*scale,-v.z*.2,1.);
            N=vec3(0.,0.,1.);
            return;
        } else if(kind>2) {
            float a=pose.x;
            mat2 r=mat2(cos(a),sin(a),-sin(a),cos(a));
            p.xz=r*(p.xz-vec2(0.,1.15))+vec2(0.,1.15);
            n.xz=r*n.xz;
        }
        vec3 v=(body*vec4(p,1.)).xyz;
        gl_Position=vec4(v.xy*scale,-v.z*.2,1.);
        N=normalize(mat3(body)*n);
        float key=max(0.,dot(n,vec3(-.511,-.681,.523)));
        float fill=max(0.,dot(n,vec3(.827,-.53,.188)));
        float rim=max(0.,dot(n,vec3(.215,.735,.644)));
        float wrap=max(0.,dot(n,vec3(0.,-.501,-.865)));
        if(kind==2) color=pigment;
        else if(kind>2) {
            float shine=.16*pow(max(0.,dot(n,normalize(vec3(-1.034,-1.487,.247)))),23.);
            color=srgb((linearRGB(pigment)*(.34+.92*key+.61*fill+1.5*rim+.36*wrap)+shine)*.98);
        } else {
            float tone=(dot(pigment,vec3(.33,.42,.25))*255.-127.)/110.;
            float bodyWeight=kind==1?.55:.69;
            float power=bodyWeight+(1.-bodyWeight)*(.39+.62*key+.43*fill+.95*rim+.25*wrap);
            vec3 c=pigment;
            vec3 edge=kind==0?vec3(.37,.31,.31):vec3(.14,.12,.15);
            if(base.a<.5) {
                c=(base.rgb*clamp(1.+tone*.94,0.,1.)+(1.-base.rgb)*clamp(tone,0.,.94)*.78)*(kind==1?.94:1.);
                edge=kind==0?.12+.12*base.rgb:.055+.08*base.rgb;
            }
            color=srgb(bindData.x*(power*linearRGB(c)+bodyWeight*edge*pow(max(0.,1.-max(0.,N.z)),2.55)));
        }
    }
"""

private const val fragment = """
    #version 300 es
    precision mediump float;
    uniform highp int kind;
    in vec3 N, color;
    out vec4 pixel;
    void main() {
        vec3 c=color;
        if(kind==0) {
            vec3 n=normalize(N);
            float k=max(0.,dot(n,normalize(vec3(-.46,.68,.72))));
            float shine=.12*pow(k,12.)+.25*pow(k,72.);
            float blue=pow(max(0.,dot(n,normalize(vec3(.82,.5,.34)))),9.);
            c+=shine*vec3(.98,1.,1.)+blue*vec3(.033,.064,.09)+pow(max(0.,1.-max(.0,n.z)),3.)*vec3(.02,.018,.05);
        }
        pixel=vec4(c,1.);
    }
"""
