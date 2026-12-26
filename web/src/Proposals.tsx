import { useEffect, useState } from 'react';
import { useInfiniteQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import DOMPurify from 'dompurify';
import { Check, FileSearch, GitPullRequestArrow, X } from 'lucide-react';
import { moment } from './format';
import { Alert, Empty, Loading } from './ui';
import { api, dataOrThrow, APIError } from './api/client';
import type { components } from './api/schema.gen';
import { useSession } from './auth-context';
type Proposal = components['schemas']['Proposal'];
function text(value: string): string { return DOMPurify.sanitize(value, { ALLOWED_TAGS: [], ALLOWED_ATTR: [], RETURN_DOM_FRAGMENT: true })?.textContent ?? ''; }
/** Shows every reviewed value in full; lists and records are laid out instead of printed as JSON. */
function Value({ value }: { value: unknown }) {
 if (value === undefined || value === null || value === '') return <span className="text-ink-3">—</span>;
 if (Array.isArray(value)) return value.length === 0 ? <span className="text-ink-3">None</span> : <ol className="grid gap-2">{value.map((item: unknown, index) => <li key={index} className="rounded-lg border border-line bg-surface p-3"><Value value={item} /></li>)}</ol>;
 if (typeof value === 'object') return <dl className="grid gap-1.5">{Object.entries(value).map(([key, item]) => <div key={key} className="grid gap-x-3 sm:grid-cols-[8.5rem_minmax(0,1fr)]"><dt className="text-[13px] text-ink-2">{text(key.replaceAll('_', ' '))}</dt><dd><Value value={item} /></dd></div>)}</dl>;
 return <span className="break-words whitespace-pre-wrap">{text(String(value)).replace(/^(\d{4}-\d\d-\d\d)T(\d\d:\d\d):00Z$/, (_, date: string, time: string) => time === '00:00' ? date : date + ' ' + time + ' UTC')}</span>;
}
const statusTone: Record<string, string> = { pending: 'bg-slip-soft text-slip-strong', approved: 'bg-info-soft text-info', executed: 'bg-brand-soft text-brand-strong', failed: 'bg-danger-soft text-danger' };
export function Proposals() {
 const [now, setNow] = useState(() => Date.now());
 useEffect(() => { const timer = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(timer); }, []);
 const session = useSession(); const query = useInfiniteQuery({ queryKey: [session.workspace_id, 'proposals'], initialPageParam: undefined as string | undefined, queryFn: async ({ pageParam }) => dataOrThrow(await api.GET('/proposals', { params: { query: pageParam ? { before: pageParam } : {} } })), getNextPageParam: page => page.next_cursor ?? undefined, refetchInterval: 5000 });
 const items = query.data?.pages.flatMap(page => page.items) ?? [];
 return <main className="page max-w-5xl"><h1 className="page-title">Proposals inbox</h1><p className="lede">Review the exact changes and their sources. Nothing is applied until someone approves, and permissions are checked again before each change.</p>
  <div className="mt-8 grid gap-6">{query.isPending && <Loading label="Loading proposals…" />}{query.error && <Alert>{query.error.message}</Alert>}{!query.isPending && !query.error && items.length === 0 && <Empty icon={GitPullRequestArrow} title="No proposals yet"><p>Post a delay in chat or turn a brief into a plan. The suggested changes arrive here for review.</p><Link className="secondary" to="/plans">Start from a brief</Link></Empty>}{items.map(item => <ProposalCard key={item.id + ':' + item.version} proposal={item} now={now} />)}</div>
  {query.hasNextPage && <button className="secondary mt-6" disabled={query.isFetchingNextPage} onClick={() => { void query.fetchNextPage(); }}>Load older proposals</button>}</main>;
}
function ProposalCard({ proposal: p, now }: { proposal: Proposal; now: number }) {
 const session = useSession(); const cache = useQueryClient(); const [reason, setReason] = useState(''); const [error, setError] = useState(''); const [busy, setBusy] = useState(false);
 const expired = Date.parse(p.expires_at) <= now; const canDecide = session.role !== 'viewer' && p.status === 'pending' && !expired;
 async function decide(approve: boolean) { setBusy(true); setError(''); try { const body = { version: p.version, payload_hash: p.payload_hash }; if (approve) dataOrThrow(await api.POST('/proposals/{proposalId}/approve', { params: { path: { proposalId: p.id } }, body })); else dataOrThrow(await api.POST('/proposals/{proposalId}/reject', { params: { path: { proposalId: p.id } }, body: { ...body, reason } })); await cache.invalidateQueries({ queryKey: [session.workspace_id, 'proposals'] }); } catch (error) { setError(error instanceof APIError && error.status === 409 ? 'This proposal changed, expired, or its target is stale. Refresh and review again.' : error instanceof Error ? error.message : 'Decision failed'); await cache.invalidateQueries({ queryKey: [session.workspace_id, 'proposals'] }); } finally { setBusy(false); } }
 const fields = [...new Set([...Object.keys(p.before), ...Object.keys(p.after)])].filter(key => key === 'task_id' || key === 'project_id' || JSON.stringify(p.before[key]) !== JSON.stringify(p.after[key]));
 const isNew = Object.keys(p.before).length === 0;
 const status = expired && p.status === 'pending' ? 'expired' : p.status;
 return <article id={p.id} className="scroll-mt-20 overflow-hidden rounded-xl border border-line bg-surface shadow-card target:border-brand target:outline-2 target:outline-brand">
  <header className="flex flex-wrap items-start justify-between gap-3 px-5 pt-5 pb-4 sm:px-6"><div><h2 className="section-title first-letter:uppercase">{p.kind.replaceAll('_', ' ')}</h2><p className="hint mt-0.5">Requested by {p.requested_by_user === session.user.id ? 'you' : 'a teammate'}{status === 'pending' && ' · Expires ' + moment(p.expires_at)}</p></div><span className={'badge capitalize ' + (statusTone[status] ?? 'bg-sunken text-ink-2')}>{status}</span></header>
  <div className="overflow-x-auto border-y border-line"><table className={'table-fixed ' + (isNew ? '' : 'min-w-[640px]')}><thead><tr><th className={isNew ? 'w-1/4' : 'w-1/5'}>Field</th>{!isNew && <th>Before</th>}<th>{isNew ? 'To be created' : 'After'}</th></tr></thead><tbody>{fields.map(field => <tr key={field}><th scope="row" className="border-line px-5 [tr:not(:last-child)>&]:border-b py-3.5 align-top font-semibold break-words first-letter:uppercase">{field.replaceAll('_', ' ')}</th>{!isNew && <td className="align-top text-ink-2"><Value value={p.before[field]} /></td>}<td className="bg-brand-soft/45 align-top"><Value value={p.after[field]} /></td></tr>)}</tbody></table></div>
  <div className="grid gap-4 px-5 py-5 sm:px-6">
   <nav aria-label="Proposal sources" className="flex flex-wrap gap-x-5 gap-y-2 empty:hidden">{p.source_links.filter(source => /^(?:\/(projects|chat|meetings)\/[0-9a-f-]+(?:\?.*)?|\/plans\?brief=[0-9a-f-]+)$/.test(source.href)).map(source => <Link className="link" key={source.id} to={source.href}><FileSearch aria-hidden="true" className="size-4" />Source {source.label} · {source.id.slice(0, 8)}</Link>)}</nav>
   {p.rejection_reason && <p className="text-sm text-ink-2">Rejected: {p.rejection_reason}</p>}{p.failure_code && <p role="status" className="notice bg-danger-soft text-danger">Execution refused. The proposal may be stale, expired, or no longer permitted. No changes were applied.</p>}{p.status === 'approved' && <p role="status" className="text-sm text-ink-2">Approved and awaiting execution.</p>}
   {canDecide && <div className="flex flex-wrap items-end gap-3"><button className="primary" disabled={busy} onClick={() => { void decide(true); }}><Check aria-hidden="true" className="size-4" />Approve these changes</button><label className="ml-auto w-full sm:w-72">Reason for rejecting<input maxLength={1000} value={reason} onChange={event => setReason(event.target.value)} /></label><button className="secondary" disabled={busy || !reason.trim()} onClick={() => { void decide(false); }}><X aria-hidden="true" className="size-4" />Reject</button></div>}
   {error && <Alert>{error}</Alert>}
  </div></article>;
}
