import { RefObject, useEffect, useState } from 'react';

interface CopyButtonProps {
  text: RefObject<HTMLElement | null>;
  label: string;
  caption?: string;
  disabled?: boolean;
}

export function CopyButton({ text, label, caption = 'Copy', disabled }: CopyButtonProps) {
  const [status, setStatus] = useState<'idle' | 'copied' | 'failed'>('idle');

  useEffect(() => {
    if (status !== 'copied') return;
    const timer = window.setTimeout(() => setStatus('idle'), 2000);
    return () => window.clearTimeout(timer);
  }, [status]);

  async function copyText() {
    if (!text.current) return;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text.current.textContent ?? '');
      } else {
        // Plain HTTP on a LAN often lacks the Clipboard API. Copy the visible text.
        const selection = window.getSelection();
        if (!selection) return setStatus('failed');
        selection.selectAllChildren(text.current);
        if (!document.execCommand('copy')) return setStatus('failed');
        selection.removeAllRanges();
      }
      setStatus('copied');
    } catch {
      setStatus('failed');
    }
  }

  return (
    <>
      <button type="button" onClick={copyText} aria-label={label} disabled={disabled}>
        <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
          {status === 'copied' ? <path d="m4 12 5 5L20 6" /> : (
            <>
              <rect x="8" y="8" width="13" height="13" rx="2" />
              <path d="M15 5V3H3v12h2" />
            </>
          )}
        </svg>
        <span aria-live="polite">{status === 'copied' ? 'Copied' : caption}</span>
      </button>
      {status === 'failed' && <p role="alert" className="error">Couldn’t copy automatically. Select the text and copy it manually.</p>}
    </>
  );
}
