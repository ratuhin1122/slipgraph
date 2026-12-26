import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import DOMPurify from 'dompurify';
import { CheckSquare, MessageSquare, Mic, Search, Sparkles, X } from 'lucide-react';
import { Alert, Loading, Note } from './ui';
import { api, dataOrThrow } from './api/client';
import { useSession } from './auth-context';

function text(value: string) { return DOMPurify.sanitize(value, { ALLOWED_TAGS: [], ALLOWED_ATTR: [] }); }
function internalURL(value: string) { return /^\/(projects|chat|meetings)\/[0-9a-f-]{36}\?/.test(value) ? value : '/projects'; }
const groups = [{ type: 'task', title: 'Tasks', icon: CheckSquare }, { type: 'message', title: 'Messages', icon: MessageSquare }, { type: 'transcript_segment', title: 'Transcript segments', icon: Mic }] as const;
export function SearchPalette() {
  const session = useSession(); const [open, setOpen] = useState(false); const [mode, setMode] = useState<'search' | 'ask'>('search'); const [query, setQuery] = useState(''); const [id, setId] = useState('');
  const dialog = useRef<HTMLDialogElement>(null); const input = useRef<HTMLInputElement>(null);
  useEffect(() => { function key(event: KeyboardEvent) { if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') { event.preventDefault(); setOpen(value => !value); } } window.addEventListener('keydown', key); return () => window.removeEventListener('keydown', key); }, []);
  useEffect(() => { if (open) { dialog.current?.showModal(); input.current?.focus(); } else if (dialog.current?.open) dialog.current.close(); }, [open]);
  const request = useMutation({ mutationFn: async () => dataOrThrow(mode === 'ask' ? await api.POST('/ask', { body: { query } }) : await api.POST('/search', { body: { query } })), onMutate: () => setId(''), onSuccess: value => setId(value.id) });
  const result = useQuery({ queryKey: [session.workspace_id, 'search', id], queryFn: async () => dataOrThrow(await api.GET('/search/{requestId}', { params: { path: { requestId: id } } })), enabled: !!id && open, refetchInterval: state => ['complete', 'failed'].includes(state.state.data?.status ?? '') ? false : 700, retry: false });
  const busy = request.isPending || (!!id && !['complete', 'failed'].includes(result.data?.status ?? '') && !result.error);
  function submit(event: FormEvent) { event.preventDefault(); if (query.trim() && !busy) request.mutate(); }
  const items = result.data?.items ?? []; const claims = result.data?.claims ?? [];
  return <><button className="shell-control flex min-h-11 items-center gap-2.5 px-3 text-shell-text" onClick={() => setOpen(true)}><Search aria-hidden="true" className="size-4" />Search / Ask <kbd className="ml-auto font-sans text-xs">Ctrl+K</kbd></button><dialog ref={dialog} onClose={() => setOpen(false)} className="mx-auto mt-[8dvh] mb-auto max-h-[84dvh] w-[min(44rem,calc(100vw-2rem))] animate-rise overflow-y-auto overscroll-contain rounded-2xl bg-surface p-0 shadow-overlay" aria-label="Workspace search">
    <div className="sticky top-0 z-10 border-b border-line bg-surface p-5"><div className="mb-4 flex items-center justify-between"><h2 className="section-title">Search your workspace</h2><button className="icon-button -mr-2" aria-label="Close search" onClick={() => setOpen(false)}><X aria-hidden="true" className="size-5" /></button></div>
    <form onSubmit={submit} className="grid gap-3"><div className="segments justify-self-start">{([['search', 'Search', Search], ['ask', 'Ask', Sparkles]] as const).map(([value, label, Icon]) => <label key={value} className={'segment cursor-pointer has-focus-visible:outline-2 has-focus-visible:outline-brand' + (mode === value ? ' active' : '')}><input type="radio" name="search-mode" className="absolute inset-0 cursor-pointer opacity-0" checked={mode === value} onChange={() => { setMode(value); setId(''); request.reset(); }} /><Icon aria-hidden="true" className="size-4" />{label}</label>)}</div>
      <div className="flex flex-wrap gap-2 sm:flex-nowrap"><input ref={input} aria-label="Search query" placeholder={mode === 'ask' ? 'Ask a question about your workspace…' : 'Find tasks, messages and transcripts…'} value={query} onChange={event => setQuery(event.target.value)} maxLength={500} required /><button className="primary shrink-0" disabled={busy || !query.trim()}>{busy ? 'Working…' : mode === 'ask' ? 'Ask with citations' : 'Search'}</button></div></form></div>
    <div className="grid gap-5 p-5">
    {(request.error || result.error) && <Alert>{request.error?.message ?? result.error?.message}</Alert>}
    {result.data?.status === 'failed' && <Alert>Search could not finish. A provider, quota, or source may have changed. Try again later.</Alert>}
    {result.data?.mock && <Note>Demo mode: hashed word matching and a fixture answer, not semantic AI.</Note>}
    {busy && <Loading label="Retrieving authorized workspace content…" rows={2} />}
    {result.data?.status === 'complete' && <section aria-label="Search results" className="grid animate-rise gap-6">
      {mode === 'ask' && <section aria-label="Answer" className="rounded-xl bg-brand-soft p-5"><h3 className="flex items-center gap-2 font-bold"><Sparkles aria-hidden="true" className="size-4 text-brand" />Answer with sources</h3>{claims.length === 0 && <p className="mt-2 text-ink-2">No supported answer. Try a more specific question.</p>}{claims.map((claim, index) => <div key={index} className="mt-3"><p className="whitespace-pre-wrap">{text(claim.text)}</p><div className="mt-2 flex flex-wrap gap-2">{claim.object_ids.map(objectId => { const source = items.find(item => item.object_id === objectId); return source ? <Link key={objectId} to={internalURL(source.url)} onClick={() => setOpen(false)} className="badge min-h-7 bg-surface whitespace-normal text-brand hover:underline">{text(source.title)} · {source.type}</Link> : null; })}</div></div>)}</section>}
      {items.length === 0 && <p className="py-6 text-center text-ink-2">No matching visible objects. New content may still be indexing.</p>}
      {groups.map(({ type, title, icon: Icon }) => { const group = items.filter(item => item.type === type); return group.length > 0 && <section key={type}><h3 className="mb-2 flex items-center gap-2 text-sm font-bold"><Icon aria-hidden="true" className="size-4 text-brand" />{title}</h3><ul className="grid gap-2">{group.map(item => <li key={item.object_id}><Link to={internalURL(item.url)} onClick={() => setOpen(false)} className="block rounded-lg border border-line p-3.5 transition-colors hover:border-brand hover:bg-canvas"><strong className="text-sm">{text(item.title)}</strong><p className="mt-0.5 line-clamp-3 text-sm whitespace-pre-wrap text-ink-2">{text(item.snippet)}</p></Link></li>)}</ul></section>; })}
    </section>}
    <p className="hint">Results contain up to 20 objects. Ask cites retrieved snippets; citations verify sources, not factual correctness. All content stays subject to your current permissions.</p>
    </div>
  </dialog></>;
}
