import { useEffect, useRef, useState } from 'preact/hooks';
import { t } from '../i18n';
import { settings } from '../store';
import { Dialog, Note, Spinner, openModal } from './kit';

// Codes on a screen, drawn and read. The picture never leaves this window.

/** A code to be read with the camera of another device. */
export function QR({ text }: { text: string }) {
  const [qr, set] = useState('');
  useEffect(() => { if (text) void import('../qr').then((m) => set(m.qrPath(text))); }, [text]);
  const cut = qr.indexOf('|');
  return <div class="qr">{qr ? <svg viewBox={qr.slice(0, cut)} shape-rendering="crispEdges" role="img" aria-label="QR"><path d={qr.slice(cut + 1)} fill="#000" /></svg> : null}</div>;
}

/** Opens the camera and gives the first code it reads that `ok` accepts. */
export function scan(text: string, ok: (code: string) => boolean): Promise<string | null> {
  return new Promise((done) => {
    let answer: string | null = null;
    openModal((close) => <Scanner text={text} got={(x) => { if (!ok(x)) return false; answer = x; close(); return true; }} close={close} gone={() => done(answer)} />);
  });
}

function Scanner({ text, got, close, gone }: { text: string; got: (code: string) => boolean; close: () => void; gone: () => void }) {
  const video = useRef<HTMLVideoElement>(null);
  const [state, setState] = useState<'open' | 'on' | 'none'>('open');
  useEffect(() => {
    let stream: MediaStream | null = null;
    let over = false;
    let timer = 0;
    void (async () => {
      try {
        const [{ default: read }, s] = await Promise.all([
          import('jsqr'),
          navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment', deviceId: settings.peek().camera ? { ideal: settings.peek().camera } : undefined, width: { ideal: 1280 }, height: { ideal: 960 } } }),
        ]);
        stream = s;
        if (over) return s.getTracks().forEach((x) => x.stop());
        const v = video.current!;
        v.srcObject = s;
        await v.play();
        setState('on');
        const c = document.createElement('canvas');
        const g = c.getContext('2d', { willReadFrequently: true })!;
        const look = () => {
          if (over) return;
          const k = Math.min(1, 900 / Math.max(1, v.videoWidth, v.videoHeight));
          c.width = Math.round(v.videoWidth * k);
          c.height = Math.round(v.videoHeight * k);
          if (c.width && c.height) {
            g.drawImage(v, 0, 0, c.width, c.height);
            const hit = read(g.getImageData(0, 0, c.width, c.height).data, c.width, c.height);
            if (hit?.data && got(hit.data)) return;
          }
          timer = window.setTimeout(look, 140);
        };
        look();
      } catch (e) {
        console.warn('camera', e);
        if (!over) setState('none');
      }
    })();
    return () => {
      over = true;
      clearTimeout(timer);
      stream?.getTracks().forEach((x) => x.stop());
      gone();
    };
  }, []);
  return (
    <Dialog title={t('scan.title')} sub={text} size="s" onClose={close}>
      {state === 'none' ? <Note kind="warn">{t('scan.none')}</Note> : <div class="scan"><video ref={video} muted playsInline />{state === 'open' && <Spinner size={28} />}</div>}
    </Dialog>
  );
}
