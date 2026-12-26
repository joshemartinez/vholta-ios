import qrcode from 'qrcode-generator';

/** "x y w h|path": the box and the drawing of a QR code with its white margin. */
export function qrPath(text: string): string {
  const q = qrcode(0, 'L');
  q.addData(text);
  q.make();
  const n = q.getModuleCount();
  let d = '';
  for (let y = 0; y < n; y++) {
    for (let x = 0; x < n; x++) {
      if (!q.isDark(y, x)) continue;
      let w = 1;
      while (x + w < n && q.isDark(y, x + w)) w++;
      d += `M${x} ${y}h${w}v1h-${w}z`;
      x += w;
    }
  }
  return `-3 -3 ${n + 6} ${n + 6}|${d}`;
}
