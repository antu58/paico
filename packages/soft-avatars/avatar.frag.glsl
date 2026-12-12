precision highp float;

uniform vec2 res;
uniform float time, shape, wide, tall, irr, st;
uniform vec3 tint, shadowTint, accentTint, blushTint;

float smin(float a, float b, float k) {
  float h = clamp(0.5 + 0.5 * (b - a) / k, 0.0, 1.0);
  return mix(b, a, h) - k * h * (1.0 - h);
}

float smax(float a, float b, float k) {
  return -smin(-a, -b, k);
}

float sdEll(vec2 p, vec2 c, vec2 r) {
  return (length((p - c) / r) - 1.0) * min(r.x, r.y);
}

float sdCirc(vec2 p, vec2 c, float r) {
  return length(p - c) - r;
}

float sdRotEll(vec2 p, vec2 c, vec2 r, float ang) {
  float cs = cos(ang), sn = sin(ang);
  vec2 d = p - c;
  vec2 q = vec2(cs * d.x - sn * d.y, sn * d.x + cs * d.y);
  return sdEll(q, vec2(0.0), r);
}

float sdSeg(vec2 p, vec2 a, vec2 b) {
  vec2 pa = p - a, ba = b - a;
  float h = clamp(dot(pa, ba) / max(dot(ba, ba), 1e-6), 0.0, 1.0);
  return length(pa - ba * h);
}

float sdArcSmile(vec2 p, vec2 c, float r, float thick) {
  vec2 d = p - c;
  float ring = abs(length(d) - r) - thick;
  float cap = min(length(d - vec2(-r, 0.0)) - thick, length(d - vec2(r, 0.0)) - thick);
  return d.y >= 0.0 ? ring : cap;
}

float mask(float d, float w) {
  return 1.0 - smoothstep(-w, w, d);
}

// Skiff 最终定稿 24 形态（shape 0..23）
// 0:C10 晴空云朵  1:C11 珊瑚贝灵  2:C12 蘑菇孢灵  3:C13 弯月眠灵  4:C14 铃兰花灵  5:C15 冰晶雪灵
// 6:C17 蝶翼梦灵  7:C18 仙人掌团  8:C01 云瓣精灵  9:C02 小独角鲸 10:C03 圆脊小龙 11:C04 美西螈
// 12:C05 小星灵  13:C06 森灵芽   14:C07 暖焰灵   15:C08 极光幽灵 16:C09 双翼云团 17:A01 猫
// 18:A07 海月水母 19:A08 长耳兔  20:A09 章鱼     21:A11 狮子     22:A13 仓鼠     23:A19 大熊猫
float bodySDF(vec2 p, float tt, float active) {
  float d = 1.0;

  if (shape < 0.5) {
    // 0: C10 晴空云朵
    d = sdEll(p, vec2(0.0, -0.14), vec2(0.42, 0.23));
    d = smin(d, sdCirc(p, vec2(-0.29, -0.06), 0.195), 0.07);
    d = smin(d, sdCirc(p, vec2( 0.29, -0.06), 0.195), 0.07);
    d = smin(d, sdCirc(p, vec2(-0.11,  0.14), 0.225), 0.075);
    d = smin(d, sdCirc(p, vec2( 0.16,  0.11), 0.185), 0.075);
  } else if (shape < 1.5) {
    // 1: C11 珊瑚贝灵
    d = sdEll(p, vec2(0.0, -0.15), vec2(0.36, 0.30));
    d = smin(d, sdEll(p, vec2(0.0, -0.30), vec2(0.24, 0.15)), 0.12);
    for (int k = 0; k < 5; k++) {
      float ang = 3.141593 * (0.14 + float(k) * 0.18);
      d = smin(d, sdCirc(p, vec2(cos(ang) * 0.30, sin(ang) * 0.28 + 0.02), 0.155), 0.07);
    }
  } else if (shape < 2.5) {
    // 2: C12 蘑菇孢灵
    float stem = sdEll(p, vec2(0.0, -0.18), vec2(0.32, 0.29));
    float cap = sdEll(p, vec2(0.0, 0.10), vec2(0.46, 0.30));
    cap = smax(cap, -(p.y + 0.03 + 0.08 * cos(p.x * 3.0)), 0.08);
    d = smin(stem, cap, 0.06);
  } else if (shape < 3.5) {
    // 3: C13 弯月眠灵
    d = smax(sdCirc(p, vec2(0.0, -0.04), 0.44), -sdCirc(p, vec2(0.28, 0.24), 0.27), 0.10);
  } else if (shape < 4.5) {
    // 4: C14 铃兰花灵
    d = sdEll(p, vec2(0.0, 0.02), vec2(0.36, 0.35));
    d = smin(d, sdCirc(p, vec2(0.0, 0.35), 0.095), 0.07);
    d = smin(d, sdRotEll(p, vec2(-0.29, -0.22), vec2(0.16, 0.19),  0.42), 0.11);
    d = smin(d, sdEll(p,    vec2( 0.00, -0.27), vec2(0.16, 0.19)), 0.11);
    d = smin(d, sdRotEll(p, vec2( 0.29, -0.22), vec2(0.16, 0.19), -0.42), 0.11);
  } else if (shape < 5.5) {
    // 5: C15 冰晶雪灵
    d = sdCirc(p, vec2(0.0, -0.04), 0.30);
    for (int k = 0; k < 6; k++) {
      float ang = 1.570796 + float(k) * 1.047198;
      d = smin(d, sdRotEll(p, vec2(cos(ang) * 0.29, sin(ang) * 0.29 - 0.04), vec2(0.105, 0.195), ang - 1.570796), 0.055);
    }
  } else if (shape < 6.5) {
    // 6: C17 蝶翼梦灵
    d = sdEll(p, vec2(0.0, -0.05), vec2(0.33, 0.39));
    float fl = 0.04 * sin(tt * 2.1);
    float wL = smin(sdRotEll(p, vec2(-0.28,  0.16), vec2(0.175, 0.165),  0.46 + fl),
                    sdRotEll(p, vec2(-0.24, -0.18), vec2(0.150, 0.145), -0.38 - fl * 0.6), 0.065);
    float wR = smin(sdRotEll(p, vec2( 0.28,  0.16), vec2(0.175, 0.165), -0.46 - fl),
                    sdRotEll(p, vec2( 0.24, -0.18), vec2(0.150, 0.145),  0.38 + fl * 0.6), 0.065);
    d = smin(d, min(wL, wR), 0.075);
  } else if (shape < 7.5) {
    // 7: C18 仙人掌团
    d = sdEll(p, vec2(0.0, -0.08), vec2(0.36, 0.39));
    float armL = smin(sdSeg(p, vec2(-0.30, -0.06), vec2(-0.42, -0.04)) - 0.085,
                      sdSeg(p, vec2(-0.42, -0.04), vec2(-0.42,  0.15)) - 0.085, 0.06);
    float armR = smin(sdSeg(p, vec2( 0.30, -0.13), vec2( 0.42, -0.11)) - 0.085,
                      sdSeg(p, vec2( 0.42, -0.11), vec2( 0.42,  0.07)) - 0.085, 0.06);
    float bud = smin(smin(sdCirc(p, vec2(-0.06, 0.34), 0.075), sdCirc(p, vec2(0.06, 0.34), 0.075), 0.04),
                     sdCirc(p, vec2(0.0, 0.37), 0.08), 0.04);
    d = smin(d, min(armL, armR), 0.06);
    d = smin(d, bud, 0.05);
  } else if (shape < 8.5) {
    // 8: C01 云瓣精灵（视觉橙）
    d = sdEll(p, vec2(0.0, -0.09), vec2(0.41, 0.41));
    d = smin(d, sdEll(p, vec2(0.0, -0.23), vec2(0.43, 0.27)), 0.16);
    d = smin(d, sdRotEll(p, vec2(-0.23,  0.20), vec2(0.18, 0.20),  0.20), 0.16);
    d = smin(d, sdRotEll(p, vec2( 0.20,  0.26), vec2(0.15, 0.22), -0.30), 0.14);
    d = smin(d, sdRotEll(p, vec2( 0.28, -0.07), vec2(0.17, 0.17),  0.12), 0.16);
  } else if (shape < 9.5) {
    // 9: C02 小独角鲸
    d = sdEll(p, vec2(0.0, -0.10), vec2(0.41, 0.38));
    d = smin(d, sdEll(p, vec2(0.0, -0.23), vec2(0.43, 0.24)), 0.16);
    d = smin(d, sdRotEll(p, vec2(-0.38, -0.19), vec2(0.13, 0.08),  0.34), 0.09);
    d = smin(d, sdRotEll(p, vec2( 0.38, -0.19), vec2(0.13, 0.08), -0.34), 0.09);
    float th = clamp((p.y - 0.15) / 0.28, 0.0, 1.0);
    float horn = length(vec2(p.x + 0.03 * th, p.y - clamp(p.y, 0.15, 0.43))) - (0.065 * (1.0 - th * 0.70));
    d = smin(d, horn, 0.06);
  } else if (shape < 10.5) {
    // 10: C03 圆脊小龙
    d = sdEll(p, vec2(-0.02, -0.10), vec2(0.39, 0.38));
    d = smin(d, sdEll(p, vec2(-0.02, -0.24), vec2(0.41, 0.24)), 0.15);
    d = smin(d, sdCirc(p, vec2(-0.06,  0.29), 0.105), 0.07);
    d = smin(d, sdCirc(p, vec2( 0.17,  0.22), 0.100), 0.07);
    d = smin(d, sdCirc(p, vec2( 0.32,  0.04), 0.092), 0.07);
    d = smin(d, sdRotEll(p, vec2(0.38, -0.24), vec2(0.18, 0.11), -0.25), 0.10);
  } else if (shape < 11.5) {
    // 11: C04 美西螈
    d = sdEll(p, vec2(0.0, -0.02), vec2(0.35, 0.41));
    d = smin(d, sdEll(p, vec2(0.0, -0.20), vec2(0.37, 0.25)), 0.15);
    float sw = 0.04 * sin(tt * 2.0);
    d = smin(d, sdRotEll(p, vec2(-0.34,  0.22), vec2(0.135, 0.068),  0.56 + sw), 0.06);
    d = smin(d, sdRotEll(p, vec2(-0.38,  0.05), vec2(0.145, 0.068),  0.12 + sw), 0.06);
    d = smin(d, sdRotEll(p, vec2(-0.34, -0.11), vec2(0.125, 0.064), -0.32 + sw), 0.06);
    d = smin(d, sdRotEll(p, vec2( 0.34,  0.22), vec2(0.135, 0.068), -0.56 - sw), 0.06);
    d = smin(d, sdRotEll(p, vec2( 0.38,  0.05), vec2(0.145, 0.068), -0.12 - sw), 0.06);
    d = smin(d, sdRotEll(p, vec2( 0.34, -0.11), vec2(0.125, 0.064),  0.32 - sw), 0.06);
  } else if (shape < 12.5) {
    // 12: C05 小星灵
    d = sdCirc(p, vec2(0.0, -0.04), 0.33);
    for (int k = 0; k < 5; k++) {
      float ang = 1.570796 + float(k) * 1.256637;
      d = smin(d, sdRotEll(p, vec2(cos(ang) * 0.26, sin(ang) * 0.26 - 0.04), vec2(0.165, 0.215), ang - 1.570796), 0.11);
    }
  } else if (shape < 13.5) {
    // 13: C06 森灵芽
    d = sdEll(p, vec2(0.0, -0.14), vec2(0.41, 0.35));
    d = smin(d, sdEll(p, vec2(0.0, -0.26), vec2(0.42, 0.23)), 0.16);
    float sw = 0.05 * sin(tt * 1.9);
    float stem = sdSeg(p, vec2(0.0, 0.14), vec2(0.0, 0.30)) - 0.042;
    float lL = sdRotEll(p, vec2(-0.17, 0.34), vec2(0.155, 0.088), -0.34 + sw);
    float lR = sdRotEll(p, vec2( 0.17, 0.35), vec2(0.165, 0.092),  0.32 - sw);
    d = smin(d, smin(stem, smin(lL, lR, 0.05), 0.06), 0.08);
  } else if (shape < 14.5) {
    // 14: C07 暖焰灵
    d = sdEll(p, vec2(0.0, -0.17), vec2(0.40, 0.31));
    d = smin(d, sdEll(p, vec2(0.0, -0.27), vec2(0.41, 0.21)), 0.14);
    float wig = 0.025 * sin(tt * 2.4);
    float fMid = sdRotEll(p, vec2( 0.00 + wig,       0.20), vec2(0.130, 0.28), -0.14 + wig);
    float fL   = sdRotEll(p, vec2(-0.24 - wig * 0.6, 0.12), vec2(0.105, 0.22),  0.28);
    float fR   = sdRotEll(p, vec2( 0.25 + wig * 0.6, 0.08), vec2(0.100, 0.20), -0.34);
    d = smin(d, smin(fMid, min(fL, fR), 0.075), 0.085);
  } else if (shape < 15.5) {
    // 15: C08 极光幽灵
    d = sdEll(p, vec2(0.0, 0.04), vec2(0.38, 0.37));
    d = smin(d, sdRotEll(p, vec2(-0.37, -0.02), vec2(0.135, 0.082), -0.45), 0.09);
    d = smin(d, sdRotEll(p, vec2( 0.37, -0.02), vec2(0.135, 0.082),  0.45), 0.09);
    float wv = 0.018 * sin(tt * 2.2);
    d = smin(d, sdRotEll(p, vec2(-0.24, -0.28 + wv), vec2(0.145, 0.175),  0.18), 0.12);
    d = smin(d, sdRotEll(p, vec2( 0.00, -0.32 - wv), vec2(0.145, 0.185),  0.00), 0.12);
    d = smin(d, sdRotEll(p, vec2( 0.24, -0.28 + wv), vec2(0.145, 0.175), -0.18), 0.12);
  } else if (shape < 16.5) {
    // 16: C09 双翼云团
    d = sdEll(p, vec2(0.0, -0.04), vec2(0.35, 0.41));
    d = smin(d, sdEll(p, vec2(0.0, -0.21), vec2(0.37, 0.25)), 0.15);
    float fl = 0.06 * sin(tt * 2.1);
    float wL = smin(sdRotEll(p, vec2(-0.36,  0.10), vec2(0.160, 0.088),  0.62 + fl),
                    sdRotEll(p, vec2(-0.34, -0.05), vec2(0.135, 0.075),  0.28 + fl * 0.6), 0.055);
    float wR = smin(sdRotEll(p, vec2( 0.36,  0.10), vec2(0.160, 0.088), -0.62 - fl),
                    sdRotEll(p, vec2( 0.34, -0.05), vec2(0.135, 0.075), -0.28 - fl * 0.6), 0.055);
    d = smin(d, min(wL, wR), 0.075);
  } else if (shape < 17.5) {
    // 17: A01 猫
    d = sdEll(p, vec2(0.0, -0.09), vec2(0.39, 0.39));
    d = smin(d, sdEll(p, vec2(0.0, -0.23), vec2(0.41, 0.25)), 0.15);
    d = smin(d, sdRotEll(p, vec2(-0.20, 0.28), vec2(0.115, 0.21),  0.16), 0.10);
    d = smin(d, sdRotEll(p, vec2( 0.20, 0.28), vec2(0.115, 0.21), -0.16), 0.10);
  } else if (shape < 18.5) {
    // 18: A07 海月水母
    d = sdEll(p, vec2(0.0, 0.02), vec2(0.44, 0.36));
    d = smin(d, sdRotEll(p, vec2(-0.25, 0.16), vec2(0.22, 0.19),  0.20), 0.16);
    d = smin(d, sdRotEll(p, vec2( 0.24, 0.14), vec2(0.22, 0.19), -0.18), 0.16);
    d = smin(d, sdCirc(p, vec2(-0.24, -0.30), 0.14), 0.12);
    d = smin(d, sdCirc(p, vec2( 0.00, -0.34), 0.15), 0.12);
    d = smin(d, sdCirc(p, vec2( 0.24, -0.30), 0.14), 0.12);
  } else if (shape < 19.5) {
    // 19: A08 长耳兔
    d = sdEll(p, vec2(0.0, -0.14), vec2(0.41, 0.35));
    d = smin(d, sdRotEll(p, vec2(-0.15, 0.27), vec2(0.11, 0.23),  0.12), 0.10);
    d = smin(d, sdRotEll(p, vec2( 0.15, 0.23), vec2(0.11, 0.19), -0.16), 0.10);
    d = smin(d, sdRotEll(p, vec2( 0.25, 0.30), vec2(0.13, 0.085), -0.56), 0.08);
  } else if (shape < 20.5) {
    // 20: A09 章鱼
    d = sdEll(p, vec2(0.0, 0.04), vec2(0.40, 0.38));
    d = smin(d, sdRotEll(p, vec2(-0.34, -0.26), vec2(0.14, 0.16),  0.42), 0.12);
    d = smin(d, sdRotEll(p, vec2(-0.12, -0.33), vec2(0.13, 0.16),  0.10), 0.12);
    d = smin(d, sdRotEll(p, vec2( 0.12, -0.33), vec2(0.13, 0.16), -0.10), 0.12);
    d = smin(d, sdRotEll(p, vec2( 0.34, -0.26), vec2(0.14, 0.16), -0.42), 0.12);
  } else if (shape < 21.5) {
    // 21: A11 狮子
    d = sdCirc(p, vec2(0.0, -0.06), 0.39);
    for (int k = 0; k < 8; k++) {
      float ang = float(k) * 0.785398 + 0.392699;
      d = smin(d, sdCirc(p, vec2(cos(ang) * 0.34, sin(ang) * 0.33 - 0.06), 0.155), 0.08);
    }
  } else if (shape < 22.5) {
    // 22: A13 仓鼠
    d = sdEll(p, vec2(0.0, -0.04), vec2(0.39, 0.40));
    d = smin(d, sdCirc(p, vec2(-0.23, -0.18), 0.23), 0.14);
    d = smin(d, sdCirc(p, vec2( 0.23, -0.18), 0.23), 0.14);
    d = smin(d, sdCirc(p, vec2(-0.24,  0.28), 0.10), 0.07);
    d = smin(d, sdCirc(p, vec2( 0.24,  0.28), 0.10), 0.07);
  } else {
    // 23: A19 大熊猫
    d = sdEll(p, vec2(0.0, -0.12), vec2(0.43, 0.37));
    d = smin(d, sdEll(p, vec2(0.0, -0.24), vec2(0.44, 0.24)), 0.15);
    d = smin(d, sdCirc(p, vec2(-0.34, 0.20), 0.145), 0.07);
    d = smin(d, sdCirc(p, vec2( 0.34, 0.20), 0.145), 0.07);
  }

  d += irr * 0.009 * sin(p.x * 5.0 + p.y * 4.0 + tt * 0.9) * cos(p.y * 4.5 - tt * 0.7);

  if (active > 0.5) {
    for (int i = 0; i < 3; i++) {
      float fi = float(i);
      float ang = tt * 1.45 + fi * 2.094395;
      vec2 c = vec2(cos(ang) * 0.54, sin(ang) * 0.45 - 0.02);
      d = smin(d, sdCirc(p, c, 0.048 + fi * 0.007), 0.11);
    }
  }
  return d;
}

void main() {
  // 收紧默认取景视野（1.66 替代原 2.0），全 24 形态 × 全 6 状态实测 0 裁边，并与紧致静态 PNG 比例自然衔接
  vec2 uv = (gl_FragCoord.xy / res - 0.5) * 1.66 + vec2(0.0, -0.025);
  float tt = time;

  float listening = st == 1.0 ? 1.0 : 0.0;
  float thinking  = st == 2.0 ? 1.0 : 0.0;
  float active    = st == 3.0 ? 1.0 : 0.0;
  float eager     = st == 4.0 ? 1.0 : 0.0;
  float complete  = st == 5.0 ? 1.0 : 0.0;

  float pulse = sin(tt * (2.0 + listening * 2.2)) * (0.020 + 0.032 * active + 0.062 * eager + 0.026 * listening);
  float bob = 0.020 * sin(tt * 1.75) + eager * 0.075 * (0.5 + 0.5 * sin(tt * 4.0));

  vec2 p = uv;
  p.y = p.y - bob + 0.015;
  p /= vec2(wide * (1.0 + pulse), tall * (1.0 - pulse));

  vec2 w = p + vec2(0.014 * irr * sin(p.y * 5.6 + tt * 1.4), 0.011 * irr * sin(p.x * 6.0 - tt * 1.1));
  float d = bodySDF(w, tt, active);

  float eps = 0.055;
  vec2 grad = vec2(
    bodySDF(w + vec2(eps, 0.0), tt, active) - bodySDF(w - vec2(eps, 0.0), tt, active),
    bodySDF(w + vec2(0.0, eps), tt, active) - bodySDF(w - vec2(0.0, eps), tt, active)
  );
  vec2 gn = normalize(grad + vec2(1e-5));
  vec2 sn = clamp(vec2(w.x / 0.56, (w.y + 0.08) / 0.56), -1.0, 1.0);
  float edgeW = 1.0 - smoothstep(0.02, 0.24, -d);
  vec2 nxy = mix(sn, gn, edgeW * 0.65);
  float nz = sqrt(clamp(1.0 - clamp(dot(nxy, nxy), 0.0, 0.96), 0.04, 1.0));
  vec3 N = vec3(nxy, nz);

  float alpha = mask(d, 0.008);
  float gradT = clamp((w.y * 0.78 - w.x * 0.32 + 0.56) * 0.96, 0.0, 1.0);
  vec3 col = mix(shadowTint, tint, gradT);

  // 原生双色柔雾渐变
  if (shape < 0.5) {
    col = mix(col, vec3(0.58, 0.78, 0.96), smoothstep(-0.02, -0.34, w.y) * 0.62);
  } else if (shape < 1.5) {
    col = mix(col, vec3(0.99, 0.90, 0.70), smoothstep(0.06, 0.34, w.y) * 0.72);
  } else if (shape < 2.5) {
    float capM = smoothstep(-0.04, 0.05, w.y + 0.06 * cos(w.x * 3.0));
    vec3 capC = mix(vec3(0.84, 0.36, 0.34), vec3(0.96, 0.56, 0.50), clamp((w.y + 0.02) * 2.5, 0.0, 1.0));
    float spD = min(min(sdCirc(w, vec2(-0.18, 0.16), 0.062), sdCirc(w, vec2(0.15, 0.21), 0.054)), sdCirc(w, vec2(0.25, 0.08), 0.044));
    capC = mix(capC, vec3(1.0, 0.96, 0.92), (1.0 - smoothstep(-0.01, 0.03, spD)) * capM * 0.78);
    col = mix(col, capC, capM);
  } else if (shape < 3.5) {
    col = mix(col, vec3(0.70, 0.66, 0.92), smoothstep(0.42, 0.24, length(w - vec2(0.26, 0.22))) * 0.62);
  } else if (shape < 4.5) {
    col = mix(col, vec3(0.52, 0.84, 0.60), smoothstep(0.18, 0.36, w.y) * 0.82);
  } else if (shape < 5.5) {
    col = mix(col, vec3(0.94, 0.99, 1.00), smoothstep(0.28, 0.45, length(w - vec2(0.0, -0.04))) * 0.68);
  } else if (shape < 6.5) {
    col = mix(col, vec3(0.96, 0.66, 0.76), smoothstep(0.25, 0.45, abs(w.x)) * 0.75);
  } else if (shape < 7.5) {
    col = mix(col, vec3(0.96, 0.56, 0.64), smoothstep(0.24, 0.35, w.y) * 0.88);
  } else if (shape > 8.5 && shape < 9.5) {
    col = mix(col, vec3(0.94, 0.88, 0.76), smoothstep(0.18, 0.30, w.y) * 0.72);
  } else if (shape > 9.5 && shape < 10.5) {
    float spD = min(min(sdCirc(w, vec2(-0.06, 0.29), 0.105), sdCirc(w, vec2(0.17, 0.22), 0.100)), sdCirc(w, vec2(0.32, 0.04), 0.092));
    col = mix(col, vec3(0.92, 0.88, 0.54), (1.0 - smoothstep(-0.03, 0.05, spD)) * smoothstep(0.24, 0.38, length(w - vec2(-0.02, -0.10))) * 0.65);
  } else if (shape > 10.5 && shape < 11.5) {
    col = mix(col, vec3(0.90, 0.44, 0.56), smoothstep(0.28, 0.40, abs(w.x)) * smoothstep(-0.24, -0.04, w.y) * 0.78);
  } else if (shape > 11.5 && shape < 12.5) {
    col = mix(col, vec3(0.96, 0.64, 0.46), smoothstep(0.30, 0.48, length(w - vec2(0.0, -0.04))) * 0.60);
  } else if (shape > 12.5 && shape < 13.5) {
    col = mix(col, vec3(0.78, 0.92, 0.46), smoothstep(0.14, 0.34, w.y) * 0.76);
  } else if (shape > 13.5 && shape < 14.5) {
    float coreF = exp(-(w.x * w.x / 0.08 + (w.y + 0.16) * (w.y + 0.16) / 0.05));
    col = mix(col, vec3(1.00, 0.88, 0.54), coreF * 0.72);
    col = mix(col, vec3(0.92, 0.42, 0.32), smoothstep(0.16, 0.38, w.y) * 0.48);
  } else if (shape > 14.5 && shape < 15.5) {
    col = mix(col, vec3(0.56, 0.88, 0.90), smoothstep(-0.08, -0.38, w.y) * 0.75);
  } else if (shape > 15.5 && shape < 16.5) {
    col = mix(col, vec3(0.58, 0.78, 0.97), smoothstep(0.29, 0.44, abs(w.x)) * 0.72);
  } else if (shape > 20.5 && shape < 21.5) {
    float faceM = 1.0 - smoothstep(0.24, 0.37, length(w - vec2(0.0, -0.06)));
    col = mix(mix(col, vec3(0.78, 0.54, 0.24), 0.32), col * 1.04, faceM);
  } else if (shape > 22.5) {
    float earD = min(sdCirc(w, vec2(-0.34, 0.20), 0.145), sdCirc(w, vec2(0.34, 0.20), 0.145));
    col = mix(col, vec3(0.23, 0.27, 0.29), (1.0 - smoothstep(-0.04, 0.05, earD)) * smoothstep(-0.05, 0.14, w.y) * 0.88);
  }

  float ndotl = clamp(dot(N, normalize(vec3(-0.45, 0.66, 0.60))), 0.0, 1.0);
  col = mix(col * 0.90, col * 1.09, ndotl);

  float sss = exp(-dot(w - vec2(-0.05, 0.02), w - vec2(-0.05, 0.02)) * 2.8) * (0.33 + 0.22 * eager);
  col = mix(col, accentTint, sss);

  float rPhase = (w.y + 0.18 * w.x + 0.14 + 0.09 * sin(w.x * 3.2 + tt * 0.65)) / 0.26;
  float ribbon = exp(-rPhase * rPhase) * (0.23 + 0.12 * eager) * smoothstep(0.0, 0.12, -d);
  col = mix(col, vec3(0.985, 0.992, 1.0), ribbon);

  vec2 sp = (w - vec2(-0.18, 0.17)) / vec2(0.18, 0.12);
  float spec = exp(-dot(sp, sp) * 1.45) * 0.32 * smoothstep(0.0, 0.08, -d);
  col = mix(col, vec3(1.0), spec);

  float rimBand = smoothstep(0.008, 0.055, -d) * (1.0 - smoothstep(0.055, 0.17, -d));
  float rimTop = clamp(0.42 + 0.58 * (N.y * 0.65 - N.x * 0.35), 0.18, 1.0);
  col = mix(col, accentTint * 0.72 + vec3(0.28), rimBand * rimTop * (0.32 + 0.14 * eager));

  float edgeShade = 1.0 - smoothstep(0.0, 0.055, -d);
  col = mix(col, shadowTint * 0.86, edgeShade * 0.28);

  // 等比正圆双眼与思考态细圆框正圆眼镜
  vec2 ep = vec2(uv.x / (1.0 + pulse * 0.5), (uv.y - bob + 0.015) / (1.0 - pulse * 0.5));
  float eyeCx = (shape > 2.5 && shape < 3.5) ? -0.075 : 0.0;
  float eyeX  = (shape > 1.5 && shape < 3.5) ? 0.120 : 0.125;
  float eyeY  = -0.015;
  if (shape > 1.5 && shape < 2.5) eyeY = -0.175;
  else if (shape > 2.5 && shape < 3.5) eyeY = -0.105;
  else if (shape > 12.5 && shape < 14.5) eyeY = -0.075;
  else if ((shape > 8.5 && shape < 9.5) || (shape > 18.5 && shape < 19.5) || shape > 22.5) eyeY = -0.055;
  else if ((shape < 1.5) || (shape > 6.5 && shape < 7.5)) eyeY = -0.045;

  float blL = exp(-((ep.x - (eyeCx - eyeX - 0.060)) * (ep.x - (eyeCx - eyeX - 0.060)) / 0.012 + (ep.y - (eyeY - 0.090)) * (ep.y - (eyeY - 0.090)) / 0.0055));
  float blR = exp(-((ep.x - (eyeCx + eyeX + 0.060)) * (ep.x - (eyeCx + eyeX + 0.060)) / 0.012 + (ep.y - (eyeY - 0.090)) * (ep.y - (eyeY - 0.090)) / 0.0055));
  col = mix(col, blushTint, clamp((blL + blR) * (0.20 + 0.12 * complete + 0.08 * eager), 0.0, 0.34) * alpha);

  float blink = 1.0 - 0.88 * pow(max(0.0, cos(tt * 1.45)), 64.0);
  if (listening > 0.5) blink = 1.15;
  vec2 look = thinking > 0.5 ? vec2(sin(tt * 0.9) * 0.030, 0.018) : vec2(0.0);
  vec3 eyeCol = vec3(0.11, 0.14, 0.19);

  if (complete > 0.5 || eager > 0.5) {
    float e = min(sdArcSmile(ep, vec2(eyeCx - eyeX, eyeY - 0.012), 0.048, 0.014),
                  sdArcSmile(ep, vec2(eyeCx + eyeX, eyeY - 0.012), 0.048, 0.014));
    col = mix(col, eyeCol, mask(e, 0.004) * alpha);
  } else {
    float e = min(sdEll(ep, vec2(eyeCx - eyeX, eyeY) + look, vec2(0.035, 0.050 * blink)),
                  sdEll(ep, vec2(eyeCx + eyeX, eyeY) + look, vec2(0.035, 0.050 * blink)));
    col = mix(col, eyeCol, mask(e, 0.004) * alpha);
    if (blink > 0.65) {
      float g1 = min(sdCirc(ep, vec2(eyeCx - eyeX, eyeY) + look + vec2(-0.010, 0.017), 0.012),
                     sdCirc(ep, vec2(eyeCx + eyeX, eyeY) + look + vec2(-0.010, 0.017), 0.012));
      float g2 = min(sdCirc(ep, vec2(eyeCx - eyeX, eyeY) + look + vec2( 0.010, -0.013), 0.0052),
                     sdCirc(ep, vec2(eyeCx + eyeX, eyeY) + look + vec2( 0.010, -0.013), 0.0052));
      float gm = clamp(mask(g1, 0.003) + mask(g2, 0.0025) * 0.72, 0.0, 1.0) * alpha;
      col = mix(col, vec3(0.99, 0.995, 1.0), gm);
    }
  }

  if (thinking > 0.5) {
    float rg = (shape > 1.5 && shape < 3.5) ? 0.095 : 0.098;
    float rL = abs(sdCirc(ep, vec2(eyeCx - eyeX, eyeY), rg)) - 0.0085;
    float rR = abs(sdCirc(ep, vec2(eyeCx + eyeX, eyeY), rg)) - 0.0085;
    float br = sdSeg(ep, vec2(eyeCx - eyeX + rg - 0.004, eyeY + 0.007), vec2(eyeCx + eyeX - rg + 0.004, eyeY + 0.007)) - 0.0072;
    float lens = min(sdCirc(ep, vec2(eyeCx - eyeX, eyeY), rg - 0.006), sdCirc(ep, vec2(eyeCx + eyeX, eyeY), rg - 0.006));
    col = mix(col, vec3(0.96, 0.99, 1.0), mask(lens, 0.004) * alpha * 0.14);
    col = mix(col, vec3(0.16, 0.22, 0.30), mask(min(min(rL, rR), br), 0.0035) * alpha);
  }

  gl_FragColor = vec4(clamp(col, 0.0, 1.0), clamp(alpha, 0.0, 1.0));
}
