export class WebGL2FrameRenderer {
  private gl: WebGL2RenderingContext;
  private tex: WebGLTexture | null;
  private prog: WebGLProgram | null;
  private vao: WebGLVertexArrayObject | null;
  private width = 0;
  private height = 0;

  constructor(gl: WebGL2RenderingContext) {
    this.gl = gl;
    const vsSrc = `#version 300 es
      const vec2 pos[4] = vec2[](vec2(-1.0,-1.0), vec2(1.0,-1.0), vec2(-1.0,1.0), vec2(1.0,1.0));
      const vec2 uv[4]  = vec2[](vec2(0.0, 1.0),  vec2(1.0, 1.0), vec2(0.0, 0.0), vec2(1.0, 0.0));
      out vec2 vUv;
      void main() { vUv = uv[gl_VertexID]; gl_Position = vec4(pos[gl_VertexID], 0.0, 1.0); }
    `;
    const fsSrc = `#version 300 es
      precision mediump float;
      uniform sampler2D uTex;
      in vec2 vUv;
      out vec4 fragColor;
      void main() { fragColor = texture(uTex, vUv); }
    `;
    const vs = this.compile(gl.VERTEX_SHADER, vsSrc);
    const fs = this.compile(gl.FRAGMENT_SHADER, fsSrc);
    const prog = gl.createProgram();
    if (!vs || !fs || !prog) {
      if (vs) gl.deleteShader(vs);
      if (fs) gl.deleteShader(fs);
      if (prog) gl.deleteProgram(prog);
      throw new Error("webgl2 init failed");
    }
    gl.attachShader(prog, vs);
    gl.attachShader(prog, fs);
    gl.linkProgram(prog);
    gl.deleteShader(vs);
    gl.deleteShader(fs);
    if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
      gl.deleteProgram(prog);
      throw new Error("webgl2 link failed");
    }
    this.prog = prog;
    this.vao = gl.createVertexArray();
    this.tex = gl.createTexture();
    if (!this.tex || !this.vao || gl.isContextLost()) {
      this.dispose();
      throw new Error("webgl2 resources unavailable");
    }
    gl.bindTexture(gl.TEXTURE_2D, this.tex);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
  }

  private compile(type: number, src: string): WebGLShader | null {
    const sh = this.gl.createShader(type);
    if (!sh) return null;
    this.gl.shaderSource(sh, src);
    this.gl.compileShader(sh);
    if (!this.gl.getShaderParameter(sh, this.gl.COMPILE_STATUS)) {
      this.gl.deleteShader(sh);
      return null;
    }
    return sh;
  }

  draw(frame: VideoFrame, w: number, h: number): void {
    const gl = this.gl;
    if (!this.prog || !this.tex || !this.vao) throw new Error("webgl2 renderer disposed");
    gl.viewport(0, 0, w, h);
    gl.useProgram(this.prog);
    gl.bindVertexArray(this.vao);
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, this.tex);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, frame);
    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
    // WebGL silently discards draws on a lost context. Check upload errors
    // only for a new texture size to avoid a GPU round-trip on every frame.
    if (gl.isContextLost()) throw new Error("webgl2 context lost");
    if (w !== this.width || h !== this.height) {
      if (gl.getError() !== gl.NO_ERROR) throw new Error("webgl2 frame upload failed");
      this.width = w;
      this.height = h;
    }
  }

  dispose(): void {
    const gl = this.gl;
    if (this.tex) gl.deleteTexture(this.tex);
    if (this.vao) gl.deleteVertexArray(this.vao);
    if (this.prog) gl.deleteProgram(this.prog);
    this.tex = null;
    this.vao = null;
    this.prog = null;
  }
}
