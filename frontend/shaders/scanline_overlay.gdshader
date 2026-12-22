shader_type canvas_item;

// Transparent CRT overlay: dark scanlines, vignette, a little noise and
// flicker. It draws the effect itself instead of sampling the ColorRect's
// colour, so it works on any full-screen overlay above the UI.

uniform float scanline_opacity : hint_range(0.0, 1.0) = 0.1;
uniform float scanline_frequency : hint_range(1.0, 500.0) = 200.0;
uniform float vignette_intensity : hint_range(0.0, 1.0) = 0.3;
uniform float noise_intensity : hint_range(0.0, 0.5) = 0.02;
uniform float flicker_intensity : hint_range(0.0, 0.1) = 0.02;

float random(vec2 st) {
	return fract(sin(dot(st.xy, vec2(12.9898, 78.233))) * 43758.5453123);
}

void fragment() {
	vec2 uv = UV;

	// Dark bands across the screen.
	float scanline = sin(uv.y * scanline_frequency * PI) * 0.5 + 0.5;
	scanline = pow(scanline, 1.5) * scanline_opacity;

	// Corners fall off toward black.
	vec2 center_dist = uv - vec2(0.5);
	float vignette = clamp(dot(center_dist, center_dist) * vignette_intensity * 2.0, 0.0, 1.0);

	float noise = random(uv + TIME * 0.1) * noise_intensity;
	float flicker = random(vec2(TIME * 10.0, 0.0)) * flicker_intensity;

	float alpha = clamp(scanline + vignette + noise + flicker, 0.0, 1.0);
	COLOR = vec4(vec3(0.0), alpha);
}
