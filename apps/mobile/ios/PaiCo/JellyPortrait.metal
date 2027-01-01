#include <metal_stdlib>
using namespace metal;

// This pipeline only targets the transparent portrait, never the chat surface.
struct Vertex {
    float4 point, normal;
    uchar4 color;
    uint padding;
    uchar4 contactA, contactB;
};
struct Varying {
    float4 position [[position]];
    half3 color, normal;
    half bell;
};
struct Parameters {
    float4 tint; // sRGB, ornament index
    float4 camera; // orthographic scale, blink curvature, left and right reach
    float4x4 axes;
};

static float3 sRGBToLinear(float3 v) {
    return select(v/12.92, pow((v+0.055)/1.055, float3(2.4)), v > 0.04045);
}
static float3 linearToSRGB(float3 v) {
    return select(v*12.92, 1.055*pow(v,float3(1.0/2.4))-0.055, v > 0.00313);
}

static float3 pigment(Vertex v, int bone, constant Parameters &p) {
    float3 rgb = float3(v.color.xyz) / 255;
    if (bone >= 68) {
        if (v.color.w) {
            float2 xy = v.point.xy;
            float2 d = xy - float2(xy.x < 0 ? -0.307 : 0.307, 0);
            float shadow = (0.28 + 0.24 * (xy.x < 0 ? p.camera.z : p.camera.w)) * exp(-37*dot(d,d));
            rgb *= 1 - shadow*float3(0.83,0.78,0.32);
        }
        return rgb;
    }
    if (bone == 2 || bone == 3) return rgb;
    float3 n = v.normal.xyz;
    float3 facing = float3(p.axes[0].z,p.axes[1].z,p.axes[2].z);
    float key = saturate(dot(n,float3(-0.511,-0.681,0.523)));
    float fill = saturate(dot(n,float3(0.827,-0.53,0.188)));
    float rim = saturate(dot(n,float3(0.215,0.735,0.644)));
    float wrap = saturate(dot(n,float3(0,-0.501,-0.865)));
    float3 linear;
    if (bone == 1) {
        float gloss = 0.16 * pow(saturate(dot(n,normalize(facing+float3(-0.511,-0.681,0.523)))),23.0);
        float power = 0.34 + 0.92*key + 0.61*fill + 1.5*rim + 0.36*wrap;
        linear = (sRGBToLinear(rgb)*power + gloss)*0.98;
    } else {
        bool bell = bone == 0;
        float ao = 1;
        int ornament = int(p.tint.w) - 1;
        if (bell && ornament >= 0) {
            uchar4 contact = ornament < 4 ? v.contactA : v.contactB;
            ao -= float(contact[ornament % 4])/255;
        }
        float base = bell ? 0.69 : 0.55;
        float strength = base + (1-base)*(0.39+0.62*key+0.43*fill+0.95*rim+0.25*wrap);
        float3 edge = bell ? float3(0.37,0.31,0.31) : float3(0.14,0.12,0.15);
        float3 tint = p.tint.rgb;
        if (any(abs(tint - float3(96,104,222)/255) > 0.001)) {
            float tone = (dot(rgb,float3(0.33,0.42,0.25))*255 - 127)/110;
            rgb = (tint*saturate(1+0.94*tone) + (1-tint)*clamp(tone,0.0,0.94)*0.78)*(bell ? 1.0 : 0.94);
            edge = bell ? 0.12+0.12*tint : 0.055+0.08*tint;
        }
        float side = pow(1 - saturate(dot(n,facing)),2.55);
        linear = ao*(strength*sRGBToLinear(rgb) + edge*side*base);
    }
    return saturate(linearToSRGB(linear));
}

vertex Varying jellyVertex(uint id [[vertex_id]], const device Vertex *vertices [[buffer(0)]],
                           constant float3x4 *bones [[buffer(1)]], constant Parameters &p [[buffer(2)]]) {
    Vertex v = vertices[id];
    int i = int(v.normal.w);
    float3x4 m = bones[i];
    if (v.point.w > 0) m = m + (bones[i+1]-m)*v.point.w;
    float3 point = float4(v.point.xyz,1)*m;
    if (i == 2 || i == 3) {
        float x = v.point.x - (i == 2 ? 0.235 : 0.745);
        point.y += p.camera.y*x*x;
    }
    float3 normal = (p.axes * float4(v.normal.xyz,0))*m;
    float3 rgb = pigment(v,i,p);
    if (p.camera.x < 0) rgb = float3(dot(rgb,float3(0.2126,0.7152,0.0722)));
    return { float4(point.xy*abs(p.camera.x),0.5-0.1*point.z,1), half3(rgb), half3(normal), half(i == 0) };
}

fragment half4 jellyFragment(Varying v [[stage_in]]) {
    half3 n = normalize(v.normal);
    half edge = pow(1.h-saturate(n.z),3.h);
    half key = saturate(dot(n,normalize(half3(-0.46h,0.68h,0.72h))));
    half gloss = 0.12h*pow(key,12.h) + 0.25h*pow(key,72.h);
    half blue = pow(saturate(dot(n,normalize(half3(0.82h,0.5h,0.34h)))),9.h);
    half3 light = gloss*half3(0.98h,1,1) + blue*half3(0.033h,0.064h,0.09h) + edge*half3(0.02h,0.018h,0.05h);
    return half4(v.color + v.bell*light,1);
}
