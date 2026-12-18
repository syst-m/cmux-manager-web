/**
 * Fingerprint — the sha256 identity of a secret key. Values are never read
 * from the store; only fingerprints exist client-side (api.md §12), so this
 * shows `sha256:` + the digest, truncated with the full value in the title,
 * and a copy affordance for pasting into verification.
 */

import { useState } from 'react';

interface Props {
  fingerprint: string;
  /** Characters of the digest shown before truncation (default 16). */
  visible?: number;
}

export function Fingerprint({ fingerprint, visible = 16 }: Props) {
  const [copied, setCopied] = useState(false);
  const bare = fingerprint.replace(/^sha256:/, '');
  const shown = bare.length > visible ? `${bare.slice(0, visible)}…` : bare;

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(fingerprint);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    } catch {
      /* clipboard denied — the title attribute still carries the value */
    }
  };

  return (
    <span className="fp" title={`sha256:${bare}`}>
      sha256:{shown}
      <button onClick={copy} aria-label={`Copy fingerprint sha256:${shown}`}>
        {copied ? '✓' : '⧉'}
      </button>
    </span>
  );
}