import { useId, useLayoutEffect, useRef, type ReactNode } from 'react';
import { CircleAlert, Info, X, type LucideIcon } from 'lucide-react';

/** Two linked bars, the second one pushed later: a schedule slip. */
export function LogoMark({ className = 'size-8' }: { className?: string }) {
  return <svg viewBox="0 0 32 32" className={className} aria-hidden="true"><rect width="32" height="32" rx="9" className="fill-brand" /><rect x="6" y="8" width="13" height="5" rx="2.5" className="fill-white" /><path d="M19 10.5h2.5a2 2 0 0 1 2 2V15" className="fill-none stroke-white/60" strokeWidth="1.6" /><rect x="13" y="19" width="13" height="5" rx="2.5" className="fill-slip" /></svg>;
}

const tones = ['bg-brand-soft text-brand-strong', 'bg-slip-soft text-slip-strong', 'bg-info-soft text-info', 'bg-danger-soft text-danger', 'bg-sunken text-ink'];
export function Avatar({ name, title }: { name: string; title?: string }) {
  const tone = tones[[...name].reduce((sum, letter) => sum + letter.charCodeAt(0), 0) % tones.length];
  const initials = name.split(/\s+/).map(word => word.charAt(0)).join('').slice(0, 2).toUpperCase();
  return <span aria-hidden="true" title={title} className={'grid size-8 shrink-0 place-items-center rounded-full text-xs font-bold ' + tone}>{initials}</span>;
}

export function Alert({ children, className = '' }: { children: ReactNode; className?: string }) {
  return <p role="alert" className={'notice bg-danger-soft text-danger ' + className}><CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" /><span>{children}</span></p>;
}
export function Note({ children, className = '' }: { children: ReactNode; className?: string }) {
  return <p className={'notice bg-info-soft text-info ' + className}><Info aria-hidden="true" className="mt-0.5 size-4 shrink-0" /><span>{children}</span></p>;
}

export function Loading({ label, rows = 3 }: { label: string; rows?: number }) {
  return <div role="status" className="grid gap-3"><span className="sr-only">{label}</span>{Array.from({ length: rows }, (_, row) => <div key={row} className="h-20 animate-pulse rounded-xl bg-sunken" />)}</div>;
}

export function Empty({ icon: Icon, title, children }: { icon: LucideIcon; title: string; children: ReactNode }) {
  return <section className="grid justify-items-center gap-2 rounded-xl border border-dashed border-line-strong px-6 py-14 text-center"><span className="mb-2 grid size-12 place-items-center rounded-xl bg-brand-soft text-brand"><Icon aria-hidden="true" className="size-6" /></span><h2 className="section-title">{title}</h2><div className="grid max-w-[46ch] justify-items-center gap-5 text-ink-2">{children}</div></section>;
}

/** Native modal dialog: the browser traps focus, closes on Escape and returns focus to the opener. */
export function Modal({ title, onClose, children, side = false }: { title: string; onClose: () => void; children: ReactNode; side?: boolean }) {
  const dialog = useRef<HTMLDialogElement>(null); const heading = useId();
  useLayoutEffect(() => { const node = dialog.current; node?.showModal(); node?.querySelector<HTMLElement>('[data-autofocus]')?.focus(); return () => node?.close(); }, []);
  const shape = side ? 'm-0 ml-auto h-dvh max-h-none w-full max-w-xl animate-slide' : 'm-auto max-h-[90dvh] w-[min(36rem,calc(100vw-2rem))] animate-rise rounded-2xl';
  return <dialog ref={dialog} aria-labelledby={heading} onClose={event => { if (event.target === dialog.current && !dialog.current.open) onClose(); }} className={'overflow-y-auto overscroll-contain bg-surface p-0 shadow-overlay ' + shape}>
    <header className="sticky top-0 z-10 flex items-center justify-between gap-4 border-b border-line bg-surface px-6 py-4"><h2 id={heading} className="section-title">{title}</h2><button type="button" className="icon-button -mr-2" aria-label="Close" onClick={onClose}><X aria-hidden="true" className="size-5" /></button></header>
    <div className="p-6">{children}</div>
  </dialog>;
}

export function Confirm({ title, children, action, busy, onConfirm, onClose }: { title: string; children: ReactNode; action: string; busy: boolean; onConfirm: () => void; onClose: () => void }) {
  return <Modal title={title} onClose={onClose}><div className="text-ink-2">{children}</div><div className="mt-6 flex flex-wrap justify-end gap-3"><button type="button" className="secondary" data-autofocus onClick={onClose}>Cancel</button><button type="button" className="danger" disabled={busy} onClick={onConfirm}>{action}</button></div></Modal>;
}
