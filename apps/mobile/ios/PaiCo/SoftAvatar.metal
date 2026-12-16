// Direct port of packages/soft-avatars/avatar.frag.glsl (Soft Agents v1).
#include <metal_stdlib>
using namespace metal;

struct Uniforms {
  float4 geometry; // resolution, time, shape
  float4 animation; // width, height, irregularity, state
  float4 tint, shadowTint, accentTint, blushTint;
  float4 origin; // viewport offset in the shared atlas
};

vertex float4 softAvatarVertex(uint vid [[vertex_id]]) {
  const float2 p[] = {float2(-1, -1), float2(3, -1), float2(-1, 3)};
  return float4(p[vid], 0, 1);
}

// The GLSL uses reversed edges in several gradients; spell out its
// interpolation to preserve that behavior on Metal as well.
float glSmoothstep(float low, float high, float v) {
  float t = clamp((v - low) / (high - low), 0.0f, 1.0f);
  return t * t * (3.0f - 2.0f * t);
}

float smin(float a, float b, float k) {
  float h = clamp(0.5f + 0.5f * (b - a) / k, 0.0f, 1.0f);
  return mix(b, a, h) - k * h * (1.0f - h);
}

float smax(float a, float b, float k) {
  return -smin(-a, -b, k);
}

float sdEll(float2 p, float2 c, float2 r) {
  return (length((p - c) / r) - 1.0f) * min(r.x, r.y);
}

float sdCirc(float2 p, float2 c, float r) {
  return length(p - c) - r;
}

float sdRotEll(float2 p, float2 c, float2 r, float ang) {
  float cs = cos(ang), sn = sin(ang);
  float2 d = p - c;
  float2 q = float2(cs * d.x - sn * d.y, sn * d.x + cs * d.y);
  return sdEll(q, float2(0.0f), r);
}

float sdSeg(float2 p, float2 a, float2 b) {
  float2 pa = p - a, ba = b - a;
  float h = clamp(dot(pa, ba) / max(dot(ba, ba), 1e-6f), 0.0f, 1.0f);
  return length(pa - ba * h);
}

float sdArcSmile(float2 p, float2 c, float r, float thick) {
  float2 d = p - c;
  float ring = abs(length(d) - r) - thick;
  float cap = min(length(d - float2(-r, 0.0f)) - thick, length(d - float2(r, 0.0f)) - thick);
  return d.y >= 0.0f ? ring : cap;
}

float mask(float d, float w) {
  return 1.0f - glSmoothstep(-w, w, d);
}

// Skiff 最终定稿 24 形态（shape 0..23）
// 0:C10 晴空云朵  1:C11 珊瑚贝灵  2:C12 蘑菇孢灵  3:C13 弯月眠灵  4:C14 铃兰花灵  5:C15 冰晶雪灵
// 6:C17 蝶翼梦灵  7:C18 仙人掌团  8:C01 云瓣精灵  9:C02 小独角鲸 10:C03 圆脊小龙 11:C04 美西螈
// 12:C05 小星灵  13:C06 森灵芽   14:C07 暖焰灵   15:C08 极光幽灵 16:C09 双翼云团 17:A01 猫
// 18:A07 海月水母 19:A08 长耳兔  20:A09 章鱼     21:A11 狮子     22:A13 仓鼠     23:A19 大熊猫
float bodySDF(float2 p, float tt, float active, float shape, float irr) {
  float d = 1.0f;

  if (shape < 0.5f) {
    // 0: C10 晴空云朵
    d = sdEll(p, float2(0.0f, -0.14f), float2(0.42f, 0.23f));
    d = smin(d, sdCirc(p, float2(-0.29f, -0.06f), 0.195f), 0.07f);
    d = smin(d, sdCirc(p, float2( 0.29f, -0.06f), 0.195f), 0.07f);
    d = smin(d, sdCirc(p, float2(-0.11f,  0.14f), 0.225f), 0.075f);
    d = smin(d, sdCirc(p, float2( 0.16f,  0.11f), 0.185f), 0.075f);
  } else if (shape < 1.5f) {
    // 1: C11 珊瑚贝灵
    d = sdEll(p, float2(0.0f, -0.15f), float2(0.36f, 0.30f));
    d = smin(d, sdEll(p, float2(0.0f, -0.30f), float2(0.24f, 0.15f)), 0.12f);
    for (int k = 0; k < 5; k++) {
      float ang = 3.141593f * (0.14f + float(k) * 0.18f);
      d = smin(d, sdCirc(p, float2(cos(ang) * 0.30f, sin(ang) * 0.28f + 0.02f), 0.155f), 0.07f);
    }
  } else if (shape < 2.5f) {
    // 2: C12 蘑菇孢灵
    float stem = sdEll(p, float2(0.0f, -0.18f), float2(0.32f, 0.29f));
    float cap = sdEll(p, float2(0.0f, 0.10f), float2(0.46f, 0.30f));
    cap = smax(cap, -(p.y + 0.03f + 0.08f * cos(p.x * 3.0f)), 0.08f);
    d = smin(stem, cap, 0.06f);
  } else if (shape < 3.5f) {
    // 3: C13 弯月眠灵
    d = smax(sdCirc(p, float2(0.0f, -0.04f), 0.44f), -sdCirc(p, float2(0.28f, 0.24f), 0.27f), 0.10f);
  } else if (shape < 4.5f) {
    // 4: C14 铃兰花灵
    d = sdEll(p, float2(0.0f, 0.02f), float2(0.36f, 0.35f));
    d = smin(d, sdCirc(p, float2(0.0f, 0.35f), 0.095f), 0.07f);
    d = smin(d, sdRotEll(p, float2(-0.29f, -0.22f), float2(0.16f, 0.19f),  0.42f), 0.11f);
    d = smin(d, sdEll(p,    float2( 0.00f, -0.27f), float2(0.16f, 0.19f)), 0.11f);
    d = smin(d, sdRotEll(p, float2( 0.29f, -0.22f), float2(0.16f, 0.19f), -0.42f), 0.11f);
  } else if (shape < 5.5f) {
    // 5: C15 冰晶雪灵
    d = sdCirc(p, float2(0.0f, -0.04f), 0.30f);
    for (int k = 0; k < 6; k++) {
      float ang = 1.570796f + float(k) * 1.047198f;
      d = smin(d, sdRotEll(p, float2(cos(ang) * 0.29f, sin(ang) * 0.29f - 0.04f), float2(0.105f, 0.195f), ang - 1.570796f), 0.055f);
    }
  } else if (shape < 6.5f) {
    // 6: C17 蝶翼梦灵
    d = sdEll(p, float2(0.0f, -0.05f), float2(0.33f, 0.39f));
    float fl = 0.04f * sin(tt * 2.1f);
    float wL = smin(sdRotEll(p, float2(-0.28f,  0.16f), float2(0.175f, 0.165f),  0.46f + fl),
                    sdRotEll(p, float2(-0.24f, -0.18f), float2(0.150f, 0.145f), -0.38f - fl * 0.6f), 0.065f);
    float wR = smin(sdRotEll(p, float2( 0.28f,  0.16f), float2(0.175f, 0.165f), -0.46f - fl),
                    sdRotEll(p, float2( 0.24f, -0.18f), float2(0.150f, 0.145f),  0.38f + fl * 0.6f), 0.065f);
    d = smin(d, min(wL, wR), 0.075f);
  } else if (shape < 7.5f) {
    // 7: C18 仙人掌团
    d = sdEll(p, float2(0.0f, -0.08f), float2(0.36f, 0.39f));
    float armL = smin(sdSeg(p, float2(-0.30f, -0.06f), float2(-0.42f, -0.04f)) - 0.085f,
                      sdSeg(p, float2(-0.42f, -0.04f), float2(-0.42f,  0.15f)) - 0.085f, 0.06f);
    float armR = smin(sdSeg(p, float2( 0.30f, -0.13f), float2( 0.42f, -0.11f)) - 0.085f,
                      sdSeg(p, float2( 0.42f, -0.11f), float2( 0.42f,  0.07f)) - 0.085f, 0.06f);
    float bud = smin(smin(sdCirc(p, float2(-0.06f, 0.34f), 0.075f), sdCirc(p, float2(0.06f, 0.34f), 0.075f), 0.04f),
                     sdCirc(p, float2(0.0f, 0.37f), 0.08f), 0.04f);
    d = smin(d, min(armL, armR), 0.06f);
    d = smin(d, bud, 0.05f);
  } else if (shape < 8.5f) {
    // 8: C01 云瓣精灵（视觉橙）
    d = sdEll(p, float2(0.0f, -0.09f), float2(0.41f, 0.41f));
    d = smin(d, sdEll(p, float2(0.0f, -0.23f), float2(0.43f, 0.27f)), 0.16f);
    d = smin(d, sdRotEll(p, float2(-0.23f,  0.20f), float2(0.18f, 0.20f),  0.20f), 0.16f);
    d = smin(d, sdRotEll(p, float2( 0.20f,  0.26f), float2(0.15f, 0.22f), -0.30f), 0.14f);
    d = smin(d, sdRotEll(p, float2( 0.28f, -0.07f), float2(0.17f, 0.17f),  0.12f), 0.16f);
  } else if (shape < 9.5f) {
    // 9: C02 小独角鲸
    d = sdEll(p, float2(0.0f, -0.10f), float2(0.41f, 0.38f));
    d = smin(d, sdEll(p, float2(0.0f, -0.23f), float2(0.43f, 0.24f)), 0.16f);
    d = smin(d, sdRotEll(p, float2(-0.38f, -0.19f), float2(0.13f, 0.08f),  0.34f), 0.09f);
    d = smin(d, sdRotEll(p, float2( 0.38f, -0.19f), float2(0.13f, 0.08f), -0.34f), 0.09f);
    float th = clamp((p.y - 0.15f) / 0.28f, 0.0f, 1.0f);
    float horn = length(float2(p.x + 0.03f * th, p.y - clamp(p.y, 0.15f, 0.43f))) - (0.065f * (1.0f - th * 0.70f));
    d = smin(d, horn, 0.06f);
  } else if (shape < 10.5f) {
    // 10: C03 圆脊小龙
    d = sdEll(p, float2(-0.02f, -0.10f), float2(0.39f, 0.38f));
    d = smin(d, sdEll(p, float2(-0.02f, -0.24f), float2(0.41f, 0.24f)), 0.15f);
    d = smin(d, sdCirc(p, float2(-0.06f,  0.29f), 0.105f), 0.07f);
    d = smin(d, sdCirc(p, float2( 0.17f,  0.22f), 0.100f), 0.07f);
    d = smin(d, sdCirc(p, float2( 0.32f,  0.04f), 0.092f), 0.07f);
    d = smin(d, sdRotEll(p, float2(0.38f, -0.24f), float2(0.18f, 0.11f), -0.25f), 0.10f);
  } else if (shape < 11.5f) {
    // 11: C04 美西螈
    d = sdEll(p, float2(0.0f, -0.02f), float2(0.35f, 0.41f));
    d = smin(d, sdEll(p, float2(0.0f, -0.20f), float2(0.37f, 0.25f)), 0.15f);
    float sw = 0.04f * sin(tt * 2.0f);
    d = smin(d, sdRotEll(p, float2(-0.34f,  0.22f), float2(0.135f, 0.068f),  0.56f + sw), 0.06f);
    d = smin(d, sdRotEll(p, float2(-0.38f,  0.05f), float2(0.145f, 0.068f),  0.12f + sw), 0.06f);
    d = smin(d, sdRotEll(p, float2(-0.34f, -0.11f), float2(0.125f, 0.064f), -0.32f + sw), 0.06f);
    d = smin(d, sdRotEll(p, float2( 0.34f,  0.22f), float2(0.135f, 0.068f), -0.56f - sw), 0.06f);
    d = smin(d, sdRotEll(p, float2( 0.38f,  0.05f), float2(0.145f, 0.068f), -0.12f - sw), 0.06f);
    d = smin(d, sdRotEll(p, float2( 0.34f, -0.11f), float2(0.125f, 0.064f),  0.32f - sw), 0.06f);
  } else if (shape < 12.5f) {
    // 12: C05 小星灵
    d = sdCirc(p, float2(0.0f, -0.04f), 0.33f);
    for (int k = 0; k < 5; k++) {
      float ang = 1.570796f + float(k) * 1.256637f;
      d = smin(d, sdRotEll(p, float2(cos(ang) * 0.26f, sin(ang) * 0.26f - 0.04f), float2(0.165f, 0.215f), ang - 1.570796f), 0.11f);
    }
  } else if (shape < 13.5f) {
    // 13: C06 森灵芽
    d = sdEll(p, float2(0.0f, -0.14f), float2(0.41f, 0.35f));
    d = smin(d, sdEll(p, float2(0.0f, -0.26f), float2(0.42f, 0.23f)), 0.16f);
    float sw = 0.05f * sin(tt * 1.9f);
    float stem = sdSeg(p, float2(0.0f, 0.14f), float2(0.0f, 0.30f)) - 0.042f;
    float lL = sdRotEll(p, float2(-0.17f, 0.34f), float2(0.155f, 0.088f), -0.34f + sw);
    float lR = sdRotEll(p, float2( 0.17f, 0.35f), float2(0.165f, 0.092f),  0.32f - sw);
    d = smin(d, smin(stem, smin(lL, lR, 0.05f), 0.06f), 0.08f);
  } else if (shape < 14.5f) {
    // 14: C07 暖焰灵
    d = sdEll(p, float2(0.0f, -0.17f), float2(0.40f, 0.31f));
    d = smin(d, sdEll(p, float2(0.0f, -0.27f), float2(0.41f, 0.21f)), 0.14f);
    float wig = 0.025f * sin(tt * 2.4f);
    float fMid = sdRotEll(p, float2( 0.00f + wig,       0.20f), float2(0.130f, 0.28f), -0.14f + wig);
    float fL   = sdRotEll(p, float2(-0.24f - wig * 0.6f, 0.12f), float2(0.105f, 0.22f),  0.28f);
    float fR   = sdRotEll(p, float2( 0.25f + wig * 0.6f, 0.08f), float2(0.100f, 0.20f), -0.34f);
    d = smin(d, smin(fMid, min(fL, fR), 0.075f), 0.085f);
  } else if (shape < 15.5f) {
    // 15: C08 极光幽灵
    d = sdEll(p, float2(0.0f, 0.04f), float2(0.38f, 0.37f));
    d = smin(d, sdRotEll(p, float2(-0.37f, -0.02f), float2(0.135f, 0.082f), -0.45f), 0.09f);
    d = smin(d, sdRotEll(p, float2( 0.37f, -0.02f), float2(0.135f, 0.082f),  0.45f), 0.09f);
    float wv = 0.018f * sin(tt * 2.2f);
    d = smin(d, sdRotEll(p, float2(-0.24f, -0.28f + wv), float2(0.145f, 0.175f),  0.18f), 0.12f);
    d = smin(d, sdRotEll(p, float2( 0.00f, -0.32f - wv), float2(0.145f, 0.185f),  0.00f), 0.12f);
    d = smin(d, sdRotEll(p, float2( 0.24f, -0.28f + wv), float2(0.145f, 0.175f), -0.18f), 0.12f);
  } else if (shape < 16.5f) {
    // 16: C09 双翼云团
    d = sdEll(p, float2(0.0f, -0.04f), float2(0.35f, 0.41f));
    d = smin(d, sdEll(p, float2(0.0f, -0.21f), float2(0.37f, 0.25f)), 0.15f);
    float fl = 0.06f * sin(tt * 2.1f);
    float wL = smin(sdRotEll(p, float2(-0.36f,  0.10f), float2(0.160f, 0.088f),  0.62f + fl),
                    sdRotEll(p, float2(-0.34f, -0.05f), float2(0.135f, 0.075f),  0.28f + fl * 0.6f), 0.055f);
    float wR = smin(sdRotEll(p, float2( 0.36f,  0.10f), float2(0.160f, 0.088f), -0.62f - fl),
                    sdRotEll(p, float2( 0.34f, -0.05f), float2(0.135f, 0.075f), -0.28f - fl * 0.6f), 0.055f);
    d = smin(d, min(wL, wR), 0.075f);
  } else if (shape < 17.5f) {
    // 17: A01 猫
    d = sdEll(p, float2(0.0f, -0.09f), float2(0.39f, 0.39f));
    d = smin(d, sdEll(p, float2(0.0f, -0.23f), float2(0.41f, 0.25f)), 0.15f);
    d = smin(d, sdRotEll(p, float2(-0.20f, 0.28f), float2(0.115f, 0.21f),  0.16f), 0.10f);
    d = smin(d, sdRotEll(p, float2( 0.20f, 0.28f), float2(0.115f, 0.21f), -0.16f), 0.10f);
  } else if (shape < 18.5f) {
    // 18: A07 海月水母
    d = sdEll(p, float2(0.0f, 0.02f), float2(0.44f, 0.36f));
    d = smin(d, sdRotEll(p, float2(-0.25f, 0.16f), float2(0.22f, 0.19f),  0.20f), 0.16f);
    d = smin(d, sdRotEll(p, float2( 0.24f, 0.14f), float2(0.22f, 0.19f), -0.18f), 0.16f);
    d = smin(d, sdCirc(p, float2(-0.24f, -0.30f), 0.14f), 0.12f);
    d = smin(d, sdCirc(p, float2( 0.00f, -0.34f), 0.15f), 0.12f);
    d = smin(d, sdCirc(p, float2( 0.24f, -0.30f), 0.14f), 0.12f);
  } else if (shape < 19.5f) {
    // 19: A08 长耳兔
    d = sdEll(p, float2(0.0f, -0.14f), float2(0.41f, 0.35f));
    d = smin(d, sdRotEll(p, float2(-0.15f, 0.27f), float2(0.11f, 0.23f),  0.12f), 0.10f);
    d = smin(d, sdRotEll(p, float2( 0.15f, 0.23f), float2(0.11f, 0.19f), -0.16f), 0.10f);
    d = smin(d, sdRotEll(p, float2( 0.25f, 0.30f), float2(0.13f, 0.085f), -0.56f), 0.08f);
  } else if (shape < 20.5f) {
    // 20: A09 章鱼
    d = sdEll(p, float2(0.0f, 0.04f), float2(0.40f, 0.38f));
    d = smin(d, sdRotEll(p, float2(-0.34f, -0.26f), float2(0.14f, 0.16f),  0.42f), 0.12f);
    d = smin(d, sdRotEll(p, float2(-0.12f, -0.33f), float2(0.13f, 0.16f),  0.10f), 0.12f);
    d = smin(d, sdRotEll(p, float2( 0.12f, -0.33f), float2(0.13f, 0.16f), -0.10f), 0.12f);
    d = smin(d, sdRotEll(p, float2( 0.34f, -0.26f), float2(0.14f, 0.16f), -0.42f), 0.12f);
  } else if (shape < 21.5f) {
    // 21: A11 狮子
    d = sdCirc(p, float2(0.0f, -0.06f), 0.39f);
    for (int k = 0; k < 8; k++) {
      float ang = float(k) * 0.785398f + 0.392699f;
      d = smin(d, sdCirc(p, float2(cos(ang) * 0.34f, sin(ang) * 0.33f - 0.06f), 0.155f), 0.08f);
    }
  } else if (shape < 22.5f) {
    // 22: A13 仓鼠
    d = sdEll(p, float2(0.0f, -0.04f), float2(0.39f, 0.40f));
    d = smin(d, sdCirc(p, float2(-0.23f, -0.18f), 0.23f), 0.14f);
    d = smin(d, sdCirc(p, float2( 0.23f, -0.18f), 0.23f), 0.14f);
    d = smin(d, sdCirc(p, float2(-0.24f,  0.28f), 0.10f), 0.07f);
    d = smin(d, sdCirc(p, float2( 0.24f,  0.28f), 0.10f), 0.07f);
  } else {
    // 23: A19 大熊猫
    d = sdEll(p, float2(0.0f, -0.12f), float2(0.43f, 0.37f));
    d = smin(d, sdEll(p, float2(0.0f, -0.24f), float2(0.44f, 0.24f)), 0.15f);
    d = smin(d, sdCirc(p, float2(-0.34f, 0.20f), 0.145f), 0.07f);
    d = smin(d, sdCirc(p, float2( 0.34f, 0.20f), 0.145f), 0.07f);
  }

  d += irr * 0.009f * sin(p.x * 5.0f + p.y * 4.0f + tt * 0.9f) * cos(p.y * 4.5f - tt * 0.7f);

  if (active > 0.5f) {
    for (int i = 0; i < 3; i++) {
      float fi = float(i);
      float ang = tt * 1.45f + fi * 2.094395f;
      float2 c = float2(cos(ang) * 0.54f, sin(ang) * 0.45f - 0.02f);
      d = smin(d, sdCirc(p, c, 0.048f + fi * 0.007f), 0.11f);
    }
  }
  return d;
}

fragment float4 softAvatarFragment(float4 position [[position]], constant Uniforms &u [[buffer(0)]]) {
  const float2 res = u.geometry.xy;
  const float time = u.geometry.z, shape = u.geometry.w;
  const float wide = u.animation.x, tall = u.animation.y, irr = u.animation.z, st = u.animation.w;
  const float3 tint = u.tint.xyz, shadowTint = u.shadowTint.xyz, accentTint = u.accentTint.xyz, blushTint = u.blushTint.xyz;
  // Metal has top-left coordinates; GLSL uses bottom-left pixel centers.
  // Flip before applying the shared crop and vertical offset.
  float2 local = position.xy - u.origin.xy;
  float2 uv = (float2(local.x, res.y - local.y) / res - 0.5f) * 1.66f + float2(0.0f, -0.025f);
  float tt = time;

  float listening = st == 1.0f ? 1.0f : 0.0f;
  float thinking  = st == 2.0f ? 1.0f : 0.0f;
  float active    = st == 3.0f ? 1.0f : 0.0f;
  float eager     = st == 4.0f ? 1.0f : 0.0f;
  float complete  = st == 5.0f ? 1.0f : 0.0f;

  float pulse = sin(tt * (2.0f + listening * 2.2f)) * (0.020f + 0.032f * active + 0.062f * eager + 0.026f * listening);
  float bob = 0.020f * sin(tt * 1.75f) + eager * 0.075f * (0.5f + 0.5f * sin(tt * 4.0f));

  float2 p = uv;
  p.y = p.y - bob + 0.015f;
  p /= float2(wide * (1.0f + pulse), tall * (1.0f - pulse));

  float2 w = p + float2(0.014f * irr * sin(p.y * 5.6f + tt * 1.4f), 0.011f * irr * sin(p.x * 6.0f - tt * 1.1f));
  float d = bodySDF(w, tt, active, shape, irr);

  float eps = 0.055f;
  float2 grad = float2(
    bodySDF(w + float2(eps, 0.0f), tt, active, shape, irr) - bodySDF(w - float2(eps, 0.0f), tt, active, shape, irr),
    bodySDF(w + float2(0.0f, eps), tt, active, shape, irr) - bodySDF(w - float2(0.0f, eps), tt, active, shape, irr)
  );
  float2 gn = normalize(grad + float2(1e-5f));
  float2 sn = clamp(float2(w.x / 0.56f, (w.y + 0.08f) / 0.56f), -1.0f, 1.0f);
  float edgeW = 1.0f - glSmoothstep(0.02f, 0.24f, -d);
  float2 nxy = mix(sn, gn, edgeW * 0.65f);
  float nz = sqrt(clamp(1.0f - clamp(dot(nxy, nxy), 0.0f, 0.96f), 0.04f, 1.0f));
  float3 N = float3(nxy, nz);

  float alpha = mask(d, 0.008f);
  float gradT = clamp((w.y * 0.78f - w.x * 0.32f + 0.56f) * 0.96f, 0.0f, 1.0f);
  float3 col = mix(shadowTint, tint, gradT);

  // 原生双色柔雾渐变
  if (shape < 0.5f) {
    col = mix(col, float3(0.58f, 0.78f, 0.96f), glSmoothstep(-0.02f, -0.34f, w.y) * 0.62f);
  } else if (shape < 1.5f) {
    col = mix(col, float3(0.99f, 0.90f, 0.70f), glSmoothstep(0.06f, 0.34f, w.y) * 0.72f);
  } else if (shape < 2.5f) {
    float capM = glSmoothstep(-0.04f, 0.05f, w.y + 0.06f * cos(w.x * 3.0f));
    float3 capC = mix(float3(0.84f, 0.36f, 0.34f), float3(0.96f, 0.56f, 0.50f), clamp((w.y + 0.02f) * 2.5f, 0.0f, 1.0f));
    float spD = min(min(sdCirc(w, float2(-0.18f, 0.16f), 0.062f), sdCirc(w, float2(0.15f, 0.21f), 0.054f)), sdCirc(w, float2(0.25f, 0.08f), 0.044f));
    capC = mix(capC, float3(1.0f, 0.96f, 0.92f), (1.0f - glSmoothstep(-0.01f, 0.03f, spD)) * capM * 0.78f);
    col = mix(col, capC, capM);
  } else if (shape < 3.5f) {
    col = mix(col, float3(0.70f, 0.66f, 0.92f), glSmoothstep(0.42f, 0.24f, length(w - float2(0.26f, 0.22f))) * 0.62f);
  } else if (shape < 4.5f) {
    col = mix(col, float3(0.52f, 0.84f, 0.60f), glSmoothstep(0.18f, 0.36f, w.y) * 0.82f);
  } else if (shape < 5.5f) {
    col = mix(col, float3(0.94f, 0.99f, 1.00f), glSmoothstep(0.28f, 0.45f, length(w - float2(0.0f, -0.04f))) * 0.68f);
  } else if (shape < 6.5f) {
    col = mix(col, float3(0.96f, 0.66f, 0.76f), glSmoothstep(0.25f, 0.45f, abs(w.x)) * 0.75f);
  } else if (shape < 7.5f) {
    col = mix(col, float3(0.96f, 0.56f, 0.64f), glSmoothstep(0.24f, 0.35f, w.y) * 0.88f);
  } else if (shape > 8.5f && shape < 9.5f) {
    col = mix(col, float3(0.94f, 0.88f, 0.76f), glSmoothstep(0.18f, 0.30f, w.y) * 0.72f);
  } else if (shape > 9.5f && shape < 10.5f) {
    float spD = min(min(sdCirc(w, float2(-0.06f, 0.29f), 0.105f), sdCirc(w, float2(0.17f, 0.22f), 0.100f)), sdCirc(w, float2(0.32f, 0.04f), 0.092f));
    col = mix(col, float3(0.92f, 0.88f, 0.54f), (1.0f - glSmoothstep(-0.03f, 0.05f, spD)) * glSmoothstep(0.24f, 0.38f, length(w - float2(-0.02f, -0.10f))) * 0.65f);
  } else if (shape > 10.5f && shape < 11.5f) {
    col = mix(col, float3(0.90f, 0.44f, 0.56f), glSmoothstep(0.28f, 0.40f, abs(w.x)) * glSmoothstep(-0.24f, -0.04f, w.y) * 0.78f);
  } else if (shape > 11.5f && shape < 12.5f) {
    col = mix(col, float3(0.96f, 0.64f, 0.46f), glSmoothstep(0.30f, 0.48f, length(w - float2(0.0f, -0.04f))) * 0.60f);
  } else if (shape > 12.5f && shape < 13.5f) {
    col = mix(col, float3(0.78f, 0.92f, 0.46f), glSmoothstep(0.14f, 0.34f, w.y) * 0.76f);
  } else if (shape > 13.5f && shape < 14.5f) {
    float coreF = exp(-(w.x * w.x / 0.08f + (w.y + 0.16f) * (w.y + 0.16f) / 0.05f));
    col = mix(col, float3(1.00f, 0.88f, 0.54f), coreF * 0.72f);
    col = mix(col, float3(0.92f, 0.42f, 0.32f), glSmoothstep(0.16f, 0.38f, w.y) * 0.48f);
  } else if (shape > 14.5f && shape < 15.5f) {
    col = mix(col, float3(0.56f, 0.88f, 0.90f), glSmoothstep(-0.08f, -0.38f, w.y) * 0.75f);
  } else if (shape > 15.5f && shape < 16.5f) {
    col = mix(col, float3(0.58f, 0.78f, 0.97f), glSmoothstep(0.29f, 0.44f, abs(w.x)) * 0.72f);
  } else if (shape > 20.5f && shape < 21.5f) {
    float faceM = 1.0f - glSmoothstep(0.24f, 0.37f, length(w - float2(0.0f, -0.06f)));
    col = mix(mix(col, float3(0.78f, 0.54f, 0.24f), 0.32f), col * 1.04f, faceM);
  } else if (shape > 22.5f) {
    float earD = min(sdCirc(w, float2(-0.34f, 0.20f), 0.145f), sdCirc(w, float2(0.34f, 0.20f), 0.145f));
    col = mix(col, float3(0.23f, 0.27f, 0.29f), (1.0f - glSmoothstep(-0.04f, 0.05f, earD)) * glSmoothstep(-0.05f, 0.14f, w.y) * 0.88f);
  }

  float ndotl = clamp(dot(N, normalize(float3(-0.45f, 0.66f, 0.60f))), 0.0f, 1.0f);
  col = mix(col * 0.90f, col * 1.09f, ndotl);

  float sss = exp(-dot(w - float2(-0.05f, 0.02f), w - float2(-0.05f, 0.02f)) * 2.8f) * (0.33f + 0.22f * eager);
  col = mix(col, accentTint, sss);

  float rPhase = (w.y + 0.18f * w.x + 0.14f + 0.09f * sin(w.x * 3.2f + tt * 0.65f)) / 0.26f;
  float ribbon = exp(-rPhase * rPhase) * (0.23f + 0.12f * eager) * glSmoothstep(0.0f, 0.12f, -d);
  col = mix(col, float3(0.985f, 0.992f, 1.0f), ribbon);

  float2 sp = (w - float2(-0.18f, 0.17f)) / float2(0.18f, 0.12f);
  float spec = exp(-dot(sp, sp) * 1.45f) * 0.32f * glSmoothstep(0.0f, 0.08f, -d);
  col = mix(col, float3(1.0f), spec);

  float rimBand = glSmoothstep(0.008f, 0.055f, -d) * (1.0f - glSmoothstep(0.055f, 0.17f, -d));
  float rimTop = clamp(0.42f + 0.58f * (N.y * 0.65f - N.x * 0.35f), 0.18f, 1.0f);
  col = mix(col, accentTint * 0.72f + float3(0.28f), rimBand * rimTop * (0.32f + 0.14f * eager));

  float edgeShade = 1.0f - glSmoothstep(0.0f, 0.055f, -d);
  col = mix(col, shadowTint * 0.86f, edgeShade * 0.28f);

  // 等比正圆双眼与思考态细圆框正圆眼镜
  float2 ep = float2(uv.x / (1.0f + pulse * 0.5f), (uv.y - bob + 0.015f) / (1.0f - pulse * 0.5f));
  float eyeCx = (shape > 2.5f && shape < 3.5f) ? -0.075f : 0.0f;
  float eyeX  = (shape > 1.5f && shape < 3.5f) ? 0.120f : 0.125f;
  float eyeY  = -0.015f;
  if (shape > 1.5f && shape < 2.5f) eyeY = -0.175f;
  else if (shape > 2.5f && shape < 3.5f) eyeY = -0.105f;
  else if (shape > 12.5f && shape < 14.5f) eyeY = -0.075f;
  else if ((shape > 8.5f && shape < 9.5f) || (shape > 18.5f && shape < 19.5f) || shape > 22.5f) eyeY = -0.055f;
  else if ((shape < 1.5f) || (shape > 6.5f && shape < 7.5f)) eyeY = -0.045f;

  float blL = exp(-((ep.x - (eyeCx - eyeX - 0.060f)) * (ep.x - (eyeCx - eyeX - 0.060f)) / 0.012f + (ep.y - (eyeY - 0.090f)) * (ep.y - (eyeY - 0.090f)) / 0.0055f));
  float blR = exp(-((ep.x - (eyeCx + eyeX + 0.060f)) * (ep.x - (eyeCx + eyeX + 0.060f)) / 0.012f + (ep.y - (eyeY - 0.090f)) * (ep.y - (eyeY - 0.090f)) / 0.0055f));
  col = mix(col, blushTint, clamp((blL + blR) * (0.20f + 0.12f * complete + 0.08f * eager), 0.0f, 0.34f) * alpha);

  float blink = 1.0f - 0.88f * pow(max(0.0f, cos(tt * 1.45f)), 64.0f);
  if (listening > 0.5f) blink = 1.15f;
  float2 look = thinking > 0.5f ? float2(sin(tt * 0.9f) * 0.030f, 0.018f) : float2(0.0f);
  float3 eyeCol = float3(0.11f, 0.14f, 0.19f);

  if (complete > 0.5f || eager > 0.5f) {
    float e = min(sdArcSmile(ep, float2(eyeCx - eyeX, eyeY - 0.012f), 0.048f, 0.014f),
                  sdArcSmile(ep, float2(eyeCx + eyeX, eyeY - 0.012f), 0.048f, 0.014f));
    col = mix(col, eyeCol, mask(e, 0.004f) * alpha);
  } else {
    float e = min(sdEll(ep, float2(eyeCx - eyeX, eyeY) + look, float2(0.035f, 0.050f * blink)),
                  sdEll(ep, float2(eyeCx + eyeX, eyeY) + look, float2(0.035f, 0.050f * blink)));
    col = mix(col, eyeCol, mask(e, 0.004f) * alpha);
    if (blink > 0.65f) {
      float g1 = min(sdCirc(ep, float2(eyeCx - eyeX, eyeY) + look + float2(-0.010f, 0.017f), 0.012f),
                     sdCirc(ep, float2(eyeCx + eyeX, eyeY) + look + float2(-0.010f, 0.017f), 0.012f));
      float g2 = min(sdCirc(ep, float2(eyeCx - eyeX, eyeY) + look + float2( 0.010f, -0.013f), 0.0052f),
                     sdCirc(ep, float2(eyeCx + eyeX, eyeY) + look + float2( 0.010f, -0.013f), 0.0052f));
      float gm = clamp(mask(g1, 0.003f) + mask(g2, 0.0025f) * 0.72f, 0.0f, 1.0f) * alpha;
      col = mix(col, float3(0.99f, 0.995f, 1.0f), gm);
    }
  }

  if (thinking > 0.5f) {
    float rg = (shape > 1.5f && shape < 3.5f) ? 0.095f : 0.098f;
    float rL = abs(sdCirc(ep, float2(eyeCx - eyeX, eyeY), rg)) - 0.0085f;
    float rR = abs(sdCirc(ep, float2(eyeCx + eyeX, eyeY), rg)) - 0.0085f;
    float br = sdSeg(ep, float2(eyeCx - eyeX + rg - 0.004f, eyeY + 0.007f), float2(eyeCx + eyeX - rg + 0.004f, eyeY + 0.007f)) - 0.0072f;
    float lens = min(sdCirc(ep, float2(eyeCx - eyeX, eyeY), rg - 0.006f), sdCirc(ep, float2(eyeCx + eyeX, eyeY), rg - 0.006f));
    col = mix(col, float3(0.96f, 0.99f, 1.0f), mask(lens, 0.004f) * alpha * 0.14f);
    col = mix(col, float3(0.16f, 0.22f, 0.30f), mask(min(min(rL, rR), br), 0.0035f) * alpha);
  }

  return float4(clamp(col, 0.0f, 1.0f), clamp(alpha, 0.0f, 1.0f));
}
