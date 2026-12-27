import { useEffect, useRef, useState } from 'preact/hooks';
import { t } from '../i18n';
import { loadImage, pickFiles } from '../media';
import { ios, phone, scanCamera } from '../phone';
import { settings } from '../store';
import { Dialog, Note, Spinner, openModal, toast } from './kit';

// Codes on a screen, drawn and read. The picture never leaves this window.

/** A code to be read with the camera of another device. */
export function QR({ text }: { text: string }) {
  const [qr, set] = useState('');
  useEffect(() => { if (text) void import('../qr').then((m) => set(m.qrPath(text))); }, [text]);
  const cut = qr.indexOf('|');
  return <div class="qr">{qr ? <svg viewBox={qr.slice(0, cut)} shape-rendering="crispEdges" role="img" aria-label="QR"><path d={qr.slice(cut + 1)} fill="#000" /></svg> : null}</div>;
}

/** Read a code locally. A friend code must never be treated as a pairing code. */
export async function scan(text: string, prefix: string): Promise<string | null> {
  if (ios && phone?.scan) {
    try {
      const code = await scanCamera(prefix, text, t('ui.cancel'), t('scan.other'));
      return code.startsWith(prefix) ? code : null;
    } catch {
      toast(t('scan.none'), 'bad');
      return null;
    }
  }
  return new Promise((done) => {
    let answer: string | null = null;
    openModal((close) => <Scanner text={text} prefix={prefix} got={(x) => { answer = x; close(); }} close={close} gone={() => done(answer)} />);
  });
}

/** A screenshot can be read even when the camera is unavailable. */
export async function scanPhoto(prefix: string): Promise<string | null> {
  const [file] = await pickFiles('image/*', false);
  if (!file) return null;
  const img = await loadImage(file).catch(() => { throw new Error(t('scan.missing')); });
  const { default: read } = await import('jsqr');
  const scale = Math.min(1, 1800 / Math.max(img.naturalWidth, img.naturalHeight));
  const c = document.createElement('canvas');
  c.width = Math.round(img.naturalWidth * scale);
  c.height = Math.round(img.naturalHeight * scale);
  const g = c.getContext('2d')!;
  g.drawImage(img, 0, 0, c.width, c.height);
  const code = read(g.getImageData(0, 0, c.width, c.height).data, c.width, c.height)?.data;
  if (!code) throw new Error(t('scan.missing'));
  if (!code.startsWith(prefix)) throw new Error(t('scan.other'));
  return code;
}

function Scanner({ text, prefix, got, close, gone }: { text: string; prefix: string; got: (code: string) => void; close: () => void; gone: () => void }) {
  const video = useRef<HTMLVideoElement>(null);
  const [state, setState] = useState<'open' | 'on' | 'none'>('open');
  const [error, setError] = useState('');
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
          try {
            if (v.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA && v.videoWidth && v.videoHeight) {
              const k = Math.min(1, 1280 / Math.max(v.videoWidth, v.videoHeight));
              c.width = Math.round(v.videoWidth * k);
              c.height = Math.round(v.videoHeight * k);
              g.drawImage(v, 0, 0, c.width, c.height);
              const code = read(g.getImageData(0, 0, c.width, c.height).data, c.width, c.height)?.data;
              if (code?.startsWith(prefix)) { got(code); return; }
              if (code) setError(t('scan.other'));
            }
          } catch {
            stream?.getTracks().forEach((x) => x.stop());
            setState('none');
            return;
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
      {error && <Note kind="warn">{error}</Note>}

    </Dialog>
  );
}
