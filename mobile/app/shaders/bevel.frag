#version 460 core
// Panes with thickness (spike G2, the "立体" material), after the glass of
// iOS 26 as the user's reference shows it (a round button and a title pill
// over a page of text): a dark, lightly frosted body, and a narrow rim that
// is a lens.
//
//   body  what is behind, blurred a little, let through at 1 - tint.a and
//         lifted by the tint: the page's text is a dim ghost under the label.
//   rim   the last few points before the edge bend inward, the more the
//         nearer the edge, until the edge itself shows what is under the
//         pane's middle. The rim lets nearly all of it through, so a bright
//         thing under the pane rings it in its own color, and over an empty
//         page the rim is as dark as the body.
//   light a thin soft glow on the rim's outer point and a half, a little
//         stronger toward the light (u_lx, u_ly, u_lz: where the sky is as
//         the phone is held) and across from it. It is the only thing drawn
//         that is not the backdrop; measured on the reference it is about a
//         seventh of white, gone 1.3 pt in.
//
// Builds 5 to 8 had a bevel 16 pt wide: a 44 pt button was all bevel, and
// its bending smeared the whole pane. Here the rim is 7 pt and steep.
// A pane with zoom > 1 is a lens: what is under its centre shows larger (the
// tab bar's moving selection).
//
// One shader draws up to MAX_PANES panes. The panes of one BackdropGroup push
// the same filter with all their rects, so Impeller filters their shared
// capture once (build 6 measured that per-pane filtering is the cost, not the
// capture). A pane on its own passes a count of 1.

#include <flutter/runtime_effect.glsl>

precision highp float;

#define MAX_PANES 8

uniform vec2 u_size;      // set by the engine: the input texture, physical px
uniform float u_count;    // panes in the arrays
uniform float u_sat;      // saturation of what shows through
// How far kiln-red light leans the rim toward its color, at its strongest.
#define WARM 0.55

uniform float u_spec;     // the rim light's strength
uniform float u_debug;
uniform float u_lx;       // where the light is: x right, y down, z out of the
uniform float u_ly;       // screen, a unit vector; (0, 0, 1) is overhead
uniform float u_lz;
uniform vec4 u_rect[MAX_PANES];   // left, top, right, bottom, physical px
uniform vec4 u_shape[MAX_PANES];  // corner radius, rim width, reach of the bend (px), zoom
uniform vec4 u_light[MAX_PANES];  // kiln red, the color the rim leans toward as it warms; the light's strength
uniform vec4 u_tint[MAX_PANES];   // the body's color and how dense it is
uniform vec4 u_warm[MAX_PANES];   // x: how far the light has turned kiln red, 0 white to 1 (it waits for you); y: how far the pane has faded out, 0 there to 1 gone; z, w unused
uniform sampler2D u_input;

out vec4 frag_color;

float sdRoundRect(vec2 p, vec2 halfSize, float r) {
  vec2 q = abs(p) - halfSize + r;
  return length(max(q, 0.0)) + min(max(q.x, q.y), 0.0) - r;
}

vec3 fetch(vec2 px) {
  vec2 uv = clamp(px / u_size, vec2(0.0), vec2(1.0));
#if defined(IMPELLER_TARGET_OPENGLES) && !defined(IMPELLER_OPENGLES_UNFLIPPED_DEPRECATED)
  uv.y = 1.0 - uv.y;
#endif
  return texture(u_input, uv).rgb;
}

void main() {
  vec2 frag = FlutterFragCoord().xy;

  // The pane this pixel belongs to: the one it is deepest inside.
  float best = 1e6;
  vec4 rect = vec4(0.0);
  vec4 shape = vec4(0.0);
  vec4 light = vec4(0.0);
  vec4 tint = vec4(0.0);
  vec4 warmth = vec4(0.0);
  for (int i = 0; i < MAX_PANES; i++) {
    if (float(i) >= u_count) break;
    vec4 ri = u_rect[i];
    vec2 hi = max((ri.zw - ri.xy) * 0.5, vec2(1.0));
    float di = sdRoundRect(frag - (ri.xy + ri.zw) * 0.5, hi, min(u_shape[i].x, min(hi.x, hi.y)));
    if (di < best) {
      best = di;
      rect = ri;
      shape = u_shape[i];
      light = u_light[i];
      tint = u_tint[i];
      warmth = u_warm[i];
    }
  }
  // Outside every pane: the clip never shows it.
  if (best > 1.5) {
    frag_color = vec4(0.0);
    return;
  }

  vec2 center = (rect.xy + rect.zw) * 0.5;
  vec2 halfSize = max((rect.zw - rect.xy) * 0.5, vec2(1.0));
  float least = min(halfSize.x, halfSize.y);
  float r = min(shape.x, least);
  vec2 p = frag - center;
  float d = sdRoundRect(p, halfSize, r);  // < 0 inside

  vec2 e = vec2(1.0, 0.0);
  vec2 g = vec2(sdRoundRect(p + e.xy, halfSize, r) - sdRoundRect(p - e.xy, halfSize, r),
                sdRoundRect(p + e.yx, halfSize, r) - sdRoundRect(p - e.yx, halfSize, r));
  vec2 nOut = g / max(length(g), 1e-4);

  float w = max(min(shape.y, least), 1.0);
  float x = max(-d, 0.0);                  // px in from the edge
  float s = clamp(1.0 - x / w, 0.0, 1.0);  // 1 at the edge, 0 where the rim ends

  // The bend: inward, by s^1.5. On the reference a row of text 12 pt in from
  // a pill's edge shows in the outer 3 pt of its rim, and the edge itself
  // shows the pill's middle line. Inward only: what lies past a pane filtered
  // on its own is not in its input. It stops short of the middle, so the two
  // sides of a pill never show each other's half.
  float bend = s * sqrt(s);
  vec2 shift = -nOut * min(shape.z, least * 0.92) * bend;
  // A lens shows what is under its centre larger.
  vec2 at = center + p / max(shape.w, 0.01) + shift;
  vec3 base = fetch(at);
  // Red and blue a little apart, on a pane; not on a lens, whose rim crosses
  // the labels: on their thin strokes half a pixel apart is a colored fringe.
  float split = 0.03 * clamp(1.0 - (shape.w - 1.0) * 20.0, 0.0, 1.0);
  float rr = fetch(at + shift * split).r;
  float bb = fetch(at - shift * split).b;
  vec3 c = vec3(rr, base.g, bb);
  float l = dot(c, vec3(0.2126, 0.7152, 0.0722));
  c = max(mix(vec3(l), c, u_sat), 0.0);

  float k = light.a;
  float inside = step(d, 0.0);

  // The body dims what it shows and adds its own color; the rim lets it
  // through, never less than the body does.
  float through = 1.0 - tint.a;
  float clear = bend;
  c = tint.rgb * tint.a * (1.0 + 0.3 * (k - 1.0)) + mix(through, max(through, 0.92), clear) * c;

  // The light: how far it is from overhead (0 flat on a table) and which way
  // it lies on the screen. All round, more on the side that faces it and a
  // little more on the one across (the light that crossed the pane); flat on
  // a table it is even.
  vec2 lxy = vec2(u_lx, u_ly);
  float tilt = clamp(length(lxy), 0.0, 1.0);
  vec2 toward = tilt > 0.001 ? lxy / tilt : vec2(0.0, -1.0);
  float f = dot(nOut, toward);
  float near = max(f, 0.0), far = max(-f, 0.0);
  float lobe = mix(0.85, 0.5 + near * near + 0.4 * far * far, tilt);
  float thin = pow(clamp(1.0 - x / (0.42 * w), 0.0, 1.0), 1.5);
  float wide = s;
  float glow = inside * k * lobe * (thin + 0.12 * wide * wide);
  // White light adds; kiln red (what waits for you) leans the rim toward its
  // color, or on light glass, which is near white already, adding it would
  // show nothing. A pane that turns warm or back goes from one to the other.
  // It goes all round, a little wider, so that it reads on every side; on
  // light glass a little more (u_spec is the light theme's larger one).
  float warm = clamp(warmth.x, 0.0, 1.0);
  float warmLobe = mix(0.9, 0.75 + 0.5 * near * near, tilt);
  float warmGlow = inside * k * warmLobe * (thin + 0.3 * wide * wide);
  float lean = clamp((WARM + 0.6 * u_spec) * warmGlow, 0.0, 1.0);
  c = mix(c + vec3(u_spec * glow), mix(c, light.rgb, lean), warm);

  // A pane on its way in or out: what is under it shows through, all of it
  // at 1. Such a pane filters on its own, its blur thinning with it.
  float gone = clamp(warmth.y, 0.0, 1.0);
  if (gone > 0.0) c = mix(c, fetch(frag), gone);

  if (u_debug > 0.5) {
    if (d <= 0.0 && d > -3.0) c = vec3(1.0, 0.0, 0.0);
    else if (d <= 0.0 && s > 0.0) c = mix(c, vec3(0.0, 0.6, 1.0), 0.35);
  }
  frag_color = vec4(c, 1.0);
}
