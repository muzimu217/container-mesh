import { useState } from 'react';

export type WebGLCapability = 'ok' | 'software' | 'none';

type GLContext = WebGLRenderingContext | WebGL2RenderingContext;

const SOFTWARE_RENDERER_PATTERN =
  /swiftshader|llvmpipe|softpipe|software|swrast|basic render|mesa offscreen/i;

let cachedCapability: WebGLCapability | null = null;

function readRendererString(gl: GLContext): string {
  const renderer = String(gl.getParameter(gl.RENDERER) ?? '');
  let unmasked = '';
  try {
    const debugInfo = gl.getExtension('WEBGL_debug_renderer_info') as {
      UNMASKED_RENDERER_WEBGL: number;
    } | null;
    if (debugInfo) {
      unmasked = String(gl.getParameter(debugInfo.UNMASKED_RENDERER_WEBGL) ?? '');
    }
  } catch {
    // Some browsers restrict debug renderer info; the plain RENDERER string still applies.
  }
  return `${renderer} ${unmasked}`.trim();
}

export function detectWebGLCapability(): WebGLCapability {
  if (typeof document === 'undefined') return 'none';

  const canvas = document.createElement('canvas');
  let gl: GLContext | null = null;
  try {
    gl = canvas.getContext('webgl2') ?? canvas.getContext('webgl');
  } catch {
    return 'none';
  }
  if (!gl) return 'none';

  try {
    return SOFTWARE_RENDERER_PATTERN.test(readRendererString(gl)) ? 'software' : 'ok';
  } catch {
    // A context exists but cannot report its renderer: prefer the safe 2D fallback.
    return 'software';
  } finally {
    try {
      gl.getExtension('WEBGL_lose_context')?.loseContext();
    } catch {
      // Releasing the probe context is best-effort; the capability result is already decided.
    }
  }
}

export function getWebGLCapability(): WebGLCapability {
  if (cachedCapability === null) {
    cachedCapability = detectWebGLCapability();
  }
  return cachedCapability;
}

export function useWebGLCapability(): WebGLCapability {
  const [capability] = useState<WebGLCapability>(getWebGLCapability);
  return capability;
}
