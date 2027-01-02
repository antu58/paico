#include <metal_stdlib>
#include <SwiftUI/SwiftUI_Metal.h>
using namespace metal;

// Vertical first: the subsequent horizontal pass combines only samples
// from the same screen y, so both axes use the same Gaussian at each point.
[[ stitchable ]] half4 chatDefocus(float2 position, SwiftUI::Layer layer,
                                  float2 band, float2 axis, float pill) {
    const float y = position.y + band.x;
    const half4 center = layer.sample(position);
    if (y >= band.y) return center;

    float amount = 1.0f - smoothstep(0.0f, band.y, y);
    // Carry light defocus just past the pill center, then finish in the
    // empty gap before the first row. Without a pill use the original ramp.
    if (pill > 0.0f) {
        float tail = 1.0f - smoothstep(pill, band.y, y);
        amount = mix(amount, 1.0f, 0.28f * tail);
    }
    const float2 radius = axis * amount;
    float4 sum = float4(center);
    float total = 1.0f;
    // Symmetric taps out to three standard deviations, in premultiplied RGBA.
    constexpr int steps = 18;
    #pragma unroll
    for (int i = 1; i <= steps; ++i) {
        const float t = float(i) / steps;
        const float weight = exp(-4.5f * t * t);
        const float2 offset = radius * t;
        sum += weight * (float4(layer.sample(position - offset)) + float4(layer.sample(position + offset)));
        total += 2.0f * weight;
    }
    return half4(sum / total);
}
