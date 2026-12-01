"use client";

import { useEffect, useRef } from "react";

/**
 * Fragment shader: a dark planet whose top edge rises from below the hero,
 * lit from behind so a thin hot rim and a soft glow ring it, in black space
 * full of twinkling stars. The light and the stars follow the pointer.
 * Film grain keeps the gradients from banding. The light colour comes from
 * u_colour (the brand purple).
 */
const FRAGMENT = `precision highp float;
uniform vec2 u_size;
uniform float u_height;
uniform float u_time;
uniform vec3 u_colour;
uniform float u_ratio;
uniform vec2 u_pointer;

float hash(vec2 p) {
  return fract(sin(dot(p, vec2(12.9898, 78.233))) * 43758.5453);
}
float grain() {
  return hash(gl_FragCoord.xy * 0.731 + floor(u_time * 12.0) * 1.37) - 0.5;
}

// One layer of stars: the plane is cut into square cells (cell CSS px wide);
// a "chance" fraction of cells hold one star at a random spot. Each star has
// its own size, brightness and twinkle speed. Measured in CSS pixels, so stars
// look the same at any pixel ratio.
float stars(vec2 px, float cell, float chance, float radius, float alpha, float halo, float t, float seed) {
  vec2 id = floor(px / cell);
  float h = hash(id + seed);
  if (h > chance) return 0.0;
  vec2 spot = (id + 0.1 + 0.8 * vec2(hash(id + seed + 3.1), hash(id + seed + 7.7))) * cell;
  float d = length(px - spot);
  float r = radius * mix(0.6, 1.4, hash(id + seed + 11.3));
  float disc = smoothstep(r + 0.75, r - 0.75, d);
  float glow = halo * exp(-d * d / (r * r * 9.0));
  float twinkle = 0.65 + 0.35 * sin(t * mix(0.6, 1.8, hash(id + seed + 5.3)) + h * 60.0);
  return (disc + glow) * alpha * mix(0.5, 1.0, hash(id + seed + 13.7)) * twinkle;
}

vec3 scene(vec2 uv, float aspect, float t, vec3 colour) {
  vec2 p = vec2(uv.x * aspect, uv.y);
  vec2 centre = vec2(aspect * 0.5, -1.2);
  vec2 from = p - centre;
  float edge = length(from) - 1.56;
  float around = atan(from.x, from.y);

  // The light follows the pointer (u_pointer, 0..1 with y up; the component
  // drifts it slowly when the pointer is idle): the brightest point of the
  // rim turns toward it, and the glow swells as it nears the rim.
  vec2 aim = vec2(u_pointer.x * aspect, u_pointer.y) - centre;
  float toward = atan(aim.x, aim.y);
  float near = exp(-max(length(aim) - 1.56, 0.0) * 2.5);
  float bright = (0.16 + 0.84 * exp(-pow((around - toward) * 2.6, 2.0))) * (0.85 + 0.35 * near);

  vec3 hot = mix(colour, vec3(1.0), 0.75);
  vec3 c = vec3(0.0);
  float outside = step(0.0, edge);
  c += colour * exp(-max(edge, 0.0) * 4.2) * outside * 0.6 * bright;
  c += colour * exp(-max(edge, 0.0) * 14.0) * outside * 0.7 * bright;
  c += colour * exp(edge * 16.0) * (1.0 - outside) * 0.3 * bright;
  c += hot * exp(-abs(edge) * 130.0) * 1.25 * bright;

  // Stars, far to near, only in the space outside the planet.
  // Each layer shifts against the pointer by its depth, for parallax.
  // Measured down from the top edge, so the stars stay put when the hero's
  // height changes.
  vec2 px = vec2(gl_FragCoord.x, u_size.y - gl_FragCoord.y) / u_ratio;
  vec2 shift = (u_pointer - vec2(0.5, 0.75)) * vec2(-14.0, 10.0);
  // Densities match the previous CSS starfield: about one star per 2200,
  // 9000 and 37000 px² (cell² / chance).
  float s = stars(px + shift * 0.4, 36.0, 0.60, 0.45, 0.65, 0.0, t, 1.0)
          + stars(px + shift * 1.2, 70.0, 0.55, 0.70, 0.90, 0.0, t, 2.0)
          + stars(px + shift * 2.6, 150.0, 0.60, 1.10, 1.0, 0.35, t, 3.0);
  c += vec3(0.92, 0.92, 0.95) * s * smoothstep(0.0, 0.02, edge);
  return c + grain() * (0.035 + 0.05 * bright * exp(-abs(edge) * 3.0));
}

void main() {
  // The scene is laid out against u_height, which eases toward the canvas's
  // height: when the hero grows or shrinks, the planet glides to its new size
  // and place instead of jumping. With u_height equal to the canvas height,
  // uv is plain gl_FragCoord / u_size.
  float fromTop = u_size.y - gl_FragCoord.y;
  vec2 uv = vec2(gl_FragCoord.x / u_size.x, 1.0 - fromTop / u_height);
  gl_FragColor = vec4(scene(uv, u_size.x / u_height, u_time, u_colour), 1.0);
}`;

const VERTEX = "attribute vec2 corner; void main() { gl_Position = vec4(corner, 0.0, 1.0); }";

/** Device pixels per CSS pixel, capped: sharp on Retina without a 3x fill cost. */
const MAX_PIXEL_RATIO = 1.5;

/** Reads a CSS colour ("rgb(…)" or "color(srgb …)") as 0..1 RGB for the shader. */
function cssColourToRgb(css: string): [number, number, number] {
  const parts = (css.match(/[\d.]+/g) ?? ["0", "0", "0"]).slice(0, 3).map(Number);
  const rgb = css.startsWith("color(") ? parts : parts.map((part) => part / 255);
  return [rgb[0] ?? 0, rgb[1] ?? 0, rgb[2] ?? 0];
}

/**
 * Hero background, in both themes: a WebGL eclipse lit in the brand purple,
 * in black space with stars.
 *
 * The canvas takes its CSS `color` (primary-container) as the light colour,
 * so it follows the generated M3 theme. It only draws while on screen, draws
 * one still frame with reduced motion, and leaves the black CSS background
 * showing if WebGL is unavailable or the context is lost.
 */
export function EclipseBackground({ className = "" }: { className?: string }) {
  const canvasRef = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const gl = canvas.getContext("webgl", { antialias: false, alpha: false, powerPreference: "low-power" });
    if (!gl) return;

    const compile = (type: number, source: string) => {
      const shader = gl.createShader(type)!;
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      return shader;
    };
    const vertex = compile(gl.VERTEX_SHADER, VERTEX);
    const fragment = compile(gl.FRAGMENT_SHADER, FRAGMENT);
    const program = gl.createProgram()!;
    gl.attachShader(program, vertex);
    gl.attachShader(program, fragment);
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
      console.warn("Eclipse background: shader failed to link.", gl.getProgramInfoLog(program));
      return;
    }
    gl.useProgram(program);

    // One triangle larger than the screen covers every pixel.
    const buffer = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
    const corner = gl.getAttribLocation(program, "corner");
    gl.enableVertexAttribArray(corner);
    gl.vertexAttribPointer(corner, 2, gl.FLOAT, false, 0, 0);

    const uSize = gl.getUniformLocation(program, "u_size");
    const uHeight = gl.getUniformLocation(program, "u_height");
    const uTime = gl.getUniformLocation(program, "u_time");
    const uColour = gl.getUniformLocation(program, "u_colour");
    const uRatio = gl.getUniformLocation(program, "u_ratio");
    const uPointer = gl.getUniformLocation(program, "u_pointer");
    let ratio = 1;
    // The height the scene is laid out against (device px), easing toward
    // canvas.height; 0 until the canvas has been sized.
    let height = 0;

    // Where the light points, as a fraction of the canvas (y up). It eases
    // toward the target each frame; with no pointer over the hero for a few
    // seconds (or on touch screens) the target sways slowly on its own, like
    // the original shader's drift.
    const REST = { x: 0.5, y: 0.75 };
    const target = { ...REST };
    const current = { ...REST };
    let pointerActive = false;
    let lastPointer = 0;

    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    let frame = 0;
    let visible = true;
    let lost = false;
    let colour = "";

    const draw = (now: number) => {
      frame = 0;
      if (lost) return;
      // Re-read the colour each frame: cheap, and it follows theme changes.
      const css = getComputedStyle(canvas).color;
      if (css !== colour) {
        colour = css;
        gl.uniform3fv(uColour, cssColourToRgb(css));
      }
      // Glide only while animating on screen; otherwise take the new height.
      if (!height || still || !visible) height = canvas.height;
      else if (Math.abs(canvas.height - height) < 0.5) height = canvas.height;
      else height += (canvas.height - height) * 0.12;
      gl.uniform2f(uSize, canvas.width, canvas.height);
      gl.uniform1f(uHeight, height);
      gl.uniform1f(uRatio, ratio);
      gl.uniform1f(uTime, still ? 8 : now / 1000);
      if (!still) {
        if (!pointerActive || now - lastPointer > 4000) {
          // ±0.16 rad along the rim, as in the original sway.
          const aspect = canvas.width / height || 1;
          target.x = REST.x + (Math.sin((now / 1000) * 0.3) * 0.31) / aspect;
          target.y = REST.y;
        }
        current.x += (target.x - current.x) * 0.06;
        current.y += (target.y - current.y) * 0.06;
      }
      gl.uniform2f(uPointer, current.x, current.y);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      if (visible && !still) frame = requestAnimationFrame(draw);
    };
    const schedule = () => {
      if (!frame && visible) frame = requestAnimationFrame(draw);
    };

    // Resizing a canvas clears it, so draw again right here, before the
    // browser paints, rather than on the next frame (which would show one
    // blank frame). The first sizing sets the layout height outright.
    let sized = false;
    const resizeObserver = new ResizeObserver(() => {
      ratio = Math.min(window.devicePixelRatio || 1, MAX_PIXEL_RATIO);
      canvas.width = Math.max(1, Math.round(canvas.clientWidth * ratio));
      canvas.height = Math.max(1, Math.round(canvas.clientHeight * ratio));
      gl.viewport(0, 0, canvas.width, canvas.height);
      if (!sized) height = 0;
      sized = true;
      cancelAnimationFrame(frame);
      draw(performance.now());
    });
    // Off screen: stop drawing entirely.
    const intersectionObserver = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting;
      schedule();
    });
    resizeObserver.observe(canvas);
    intersectionObserver.observe(canvas);

    const onPointerMove = (event: PointerEvent) => {
      if (event.pointerType === "touch") return;
      const rect = canvas.getBoundingClientRect();
      if (event.clientY < rect.top || event.clientY > rect.bottom) {
        pointerActive = false;
        return;
      }
      target.x = Math.min(1, Math.max(0, (event.clientX - rect.left) / rect.width));
      target.y = Math.min(1, Math.max(0, 1 - (event.clientY - rect.top) / rect.height));
      pointerActive = true;
      lastPointer = performance.now();
    };
    const onPointerLeave = () => {
      pointerActive = false;
    };
    if (!still) {
      window.addEventListener("pointermove", onPointerMove, { passive: true });
      document.documentElement.addEventListener("pointerleave", onPointerLeave);
    }

    const onContextLost = (event: Event) => {
      event.preventDefault();
      lost = true;
      cancelAnimationFrame(frame);
      frame = 0;
    };
    canvas.addEventListener("webglcontextlost", onContextLost);

    return () => {
      cancelAnimationFrame(frame);
      resizeObserver.disconnect();
      intersectionObserver.disconnect();
      canvas.removeEventListener("webglcontextlost", onContextLost);
      window.removeEventListener("pointermove", onPointerMove);
      document.documentElement.removeEventListener("pointerleave", onPointerLeave);
      gl.deleteBuffer(buffer);
      gl.deleteProgram(program);
      gl.deleteShader(vertex);
      gl.deleteShader(fragment);
      // No loseContext() here: a remount (React's double mount in development)
      // gets this same context back from the canvas and must be able to use it.
    };
  }, []);

  return (
    <div className={`eclipse-bg ${className}`} aria-hidden="true">
      <canvas ref={canvasRef} className="eclipse-bg__art" />
      <div className="eclipse-bg__fade" />
    </div>
  );
}
