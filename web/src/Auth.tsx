import { useEffect, useState, type FormEvent, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, Navigate, NavLink, useNavigate, useLocation } from 'react-router-dom';
import { Blocks, FolderKanban, GitPullRequestArrow, LogOut, Menu, MessagesSquare, Mic, Plus, Sparkles, Users, X, type LucideIcon } from 'lucide-react';
import { api, dataOrThrow, getSession, type Session } from './api/client';
import { SearchPalette } from './Search';
import { Alert, Avatar, LogoMark, Modal } from './ui';
import { AuthContext, useAuth } from './auth-context';
function clearTenantCache(cache: ReturnType<typeof useQueryClient>) { cache.removeQueries({ predicate: query => query.queryKey[0] !== 'identity-session' }); }
export function AuthProvider({ children }: { children: ReactNode }) {
  const cache = useQueryClient();
  const query = useQuery({ queryKey: ['identity-session'], queryFn: getSession, retry: false, staleTime: 60_000 });
  const session = query.data ?? null;
  useEffect(() => { if (!session) return; const timer = window.setInterval(() => { void api.POST('/auth/refresh').then(result => { if (result.data) cache.setQueryData(['identity-session'], result.data); else { clearTenantCache(cache); cache.setQueryData(['identity-session'], null); } }).catch(() => { clearTenantCache(cache); cache.setQueryData(['identity-session'], null); }); }, 10 * 60_000); return () => window.clearInterval(timer); }, [cache, session]);
  const accept = (value: Session) => { clearTenantCache(cache); cache.setQueryData(['identity-session'], value); };
  return <AuthContext value={{ session, pending: query.isPending, error: query.error?.message ?? null, accept }}>{children}</AuthContext>;
}
function Splash({ label }: { label: string }) { return <div role="status" className="grid min-h-dvh place-content-center justify-items-center gap-4 text-sm text-ink-2"><LogoMark className="size-11 animate-pulse" />{label}</div>; }
export function Protected({ children }: { children: ReactNode }) { const auth = useAuth(); const location = useLocation(); if (auth.pending) return <Splash label="Loading your workspace…" />; if (auth.error) return <div className="mx-auto max-w-md p-10"><Alert>{auth.error}</Alert></div>; return auth.session ? children : <Navigate to="/login" replace state={{ returnTo: location.pathname + location.hash }} />; }
export function Login() {
  const auth = useAuth(); const navigate = useNavigate(); const location = useLocation(); const [signup, setSignup] = useState(location.pathname === '/signup'); const [error, setError] = useState(''); const [busy, setBusy] = useState(false);
  if (auth.pending) return <Splash label="Loading your session…" />;
  if (auth.session) return <Navigate to="/projects" replace />;
  async function submit(event: FormEvent<HTMLFormElement>) { event.preventDefault(); const data = new FormData(event.currentTarget); setBusy(true); setError(''); try {
    const email = String(data.get('email')); const password = String(data.get('password'));
    const session = signup ? dataOrThrow(await api.POST('/auth/signup', { body: { email, password, display_name: String(data.get('name')), workspace_name: String(data.get('workspace')) } })) : dataOrThrow(await api.POST('/auth/login', { body: { email, password } }));
    auth.accept(session); const state: unknown = location.state; const returnTo = typeof state === 'object' && state !== null && 'returnTo' in state && typeof state.returnTo === 'string' && state.returnTo.startsWith('/') && !state.returnTo.startsWith('//') ? state.returnTo : '/projects'; navigate(returnTo, { replace: true });
  } catch (error) { setError(error instanceof Error ? error.message : 'Could not sign in'); } finally { setBusy(false); } }
  return <div className="grid min-h-dvh lg:grid-cols-[minmax(0,1fr)_minmax(0,1.15fr)]">
    <main className="mx-auto flex w-full max-w-md flex-col justify-center px-6 py-12">
      <Link to="/" className="flex items-center gap-3 self-start text-xl font-extrabold tracking-tight"><LogoMark />slipgraph</Link>
      <h1 className="page-title mt-12">{signup ? 'Create your team workspace' : 'Welcome back'}</h1>
      <p className="lede">Plan together. See downstream risk. Keep people in control.</p>
      <form onSubmit={event => { void submit(event); }} className="mt-8 grid gap-5">
        {signup && <><label>Your name<input name="name" autoComplete="name" required maxLength={100} /></label><label>Workspace name<input name="workspace" required maxLength={100} /></label></>}
        <label>Email<input name="email" type="email" autoComplete="email" required maxLength={254} /></label>
        <label>Password<input name="password" type="password" autoComplete={signup ? 'new-password' : 'current-password'} required minLength={signup ? 12 : 1} maxLength={256} />{signup && <span className="hint">Use at least 12 characters.</span>}</label>
        {error && <Alert>{error}</Alert>}
        <button className="primary" disabled={busy}>{busy ? 'Please wait…' : signup ? 'Create account' : 'Sign in'}</button>
      </form>
      <button className="link mt-6 min-h-11 self-start" onClick={() => { setSignup(!signup); setError(''); }}>{signup ? 'Already have an account? Sign in' : 'New here? Create an account'}</button>
    </main>
    <SlipPicture />
  </div>;
}
const pictureRows = [
  { title: 'Design review', x: 20, width: 96, move: '' },
  { title: 'Backend API', x: 116, width: 112, move: '' },
  { title: 'Frontend integration', x: 228, width: 92, move: 'slip-push' },
  { title: 'Launch', x: 320, width: 52, move: 'slip-push-late' },
];
/** A small schedule in motion: one task runs late and everything after it moves. */
function SlipPicture() {
  return <aside className="hidden bg-shell p-12 text-white lg:grid lg:content-center">
    <div className="mx-auto w-full max-w-xl">
      <h2 className="max-w-[18ch] text-4xl leading-[1.12] font-bold tracking-[-0.03em]">One late task moves everything after it.</h2>
      <p className="mt-4 max-w-[46ch] text-shell-text">Slipgraph shows which dates change before they change, and waits for your approval.</p>
      <svg viewBox="0 0 480 250" className="mt-12 w-full" role="img" aria-label="Example schedule: the backend API slips and the tasks after it move later">
        {[20, 116, 212, 308, 404].map((x, week) => <g key={x}><line x1={x} x2={x} y1="26" y2="240" className="stroke-shell-line" /><text x={x + 6} y="16" className="fill-shell-text text-[11px]">Week {week + 1}</text></g>)}
        {pictureRows.map((row, index) => <g key={row.title} className={row.move}>
          <rect x={row.x} y={50 + index * 50} width={row.width} height="24" rx="6" className={row.title === 'Launch' ? 'fill-white' : 'fill-brand'} />
          <text x={row.x} y={44 + index * 50} className="fill-shell-text text-[12px] font-medium">{row.title}</text>
        </g>)}
        <rect x="222" y="100" width="78" height="24" rx="6" className="slip-grow fill-slip" />
      </svg>
    </div>
  </aside>;
}
const places: Array<{ to: string; label: string; icon: LucideIcon }> = [
  { to: '/projects', label: 'Projects', icon: FolderKanban },
  { to: '/proposals', label: 'Proposals', icon: GitPullRequestArrow },
  { to: '/chat', label: 'Chat', icon: MessagesSquare },
  { to: '/meetings', label: 'Meetings', icon: Mic },
  { to: '/plans', label: 'Plan from a brief', icon: Sparkles },
];
const settings: typeof places = [
  { to: '/members', label: 'Members', icon: Users },
  { to: '/settings/integrations', label: 'Integrations', icon: Blocks },
];
function Places({ items, onGo }: { items: typeof places; onGo: () => void }) { return <ul className="grid gap-1">{items.map(({ to, label, icon: Icon }) => <li key={to}><NavLink to={to} className="nav-item" onClick={onGo}><Icon aria-hidden="true" className="size-[18px]" />{label}</NavLink></li>)}</ul>; }
export function Shell({ children }: { children: ReactNode }) {
  const { session, accept } = useAuth(); const cache = useQueryClient(); const navigate = useNavigate(); const [error, setError] = useState(''); const [busy, setBusy] = useState(false); const [menu, setMenu] = useState(false); const [naming, setNaming] = useState(false);
  const workspaces = useQuery({ queryKey: [session?.workspace_id, 'workspaces', session?.user.id], queryFn: async () => dataOrThrow(await api.GET('/auth/workspaces')), enabled: !!session, staleTime: 30_000 });
  useEffect(() => { if (!menu) return; const close = (event: KeyboardEvent) => { if (event.key === 'Escape') setMenu(false); }; window.addEventListener('keydown', close); return () => window.removeEventListener('keydown', close); }, [menu]);
  if (!session) return null;
  async function switchWorkspace(ticket: string) { setBusy(true); setError(''); try { accept(dataOrThrow(await api.POST('/auth/workspace-switch', { body: { ticket } }))); navigate('/projects'); } catch (error) { setError(error instanceof Error ? error.message : 'Switch failed'); void cache.invalidateQueries({ queryKey: [session?.workspace_id, 'workspaces'] }); } finally { setBusy(false); } }
  async function logout() { setBusy(true); try { const result = await api.POST('/auth/logout'); if (result.error) throw new Error('Sign out failed'); clearTenantCache(cache); cache.setQueryData(['identity-session'], null); navigate('/login'); } catch (error) { setError(error instanceof Error ? error.message : 'Sign out failed'); } finally { setBusy(false); } }
  async function createWorkspace(event: FormEvent<HTMLFormElement>) { event.preventDefault(); const name = String(new FormData(event.currentTarget).get('name')); setBusy(true); setError(''); try { accept(dataOrThrow(await api.POST('/auth/workspaces', { body: { name } }))); setNaming(false); navigate('/projects'); } catch (error) { setError(error instanceof Error ? error.message : 'Could not create workspace'); } finally { setBusy(false); } }
  return <div className="lg:grid lg:grid-cols-[256px_minmax(0,1fr)]">
    <a href="#content" className="sr-only z-50 rounded-lg bg-surface px-4 py-3 font-semibold focus:not-sr-only focus:fixed focus:top-3 focus:left-3">Skip to content</a>
    <div className="sticky top-0 z-20 flex h-14 items-center gap-3 bg-shell px-3 text-white lg:hidden"><button className="grid size-11 place-items-center rounded-lg hover:bg-shell-raised focus-visible:outline-white" aria-label="Open menu" aria-expanded={menu} onClick={() => setMenu(true)}><Menu aria-hidden="true" className="size-5" /></button><LogoMark className="size-7" /><span className="truncate font-bold">{session.workspace_name}</span></div>
    {menu && <div className="fixed inset-0 z-30 bg-shell/60 lg:hidden" onClick={() => setMenu(false)} />}
    <header className={'fixed inset-y-0 left-0 z-40 flex w-[272px] flex-col gap-5 overflow-y-auto bg-shell p-4 text-white transition-[translate,visibility] duration-200 lg:visible lg:sticky lg:top-0 lg:h-dvh lg:w-auto lg:translate-x-0 [&_:focus-visible]:outline-white ' + (menu ? 'translate-x-0' : 'invisible -translate-x-full')}>
      <div className="flex items-center justify-between"><Link to="/projects" className="flex items-center gap-2.5 px-1 text-lg font-extrabold tracking-tight"><LogoMark />slipgraph</Link><button className="grid size-11 place-items-center rounded-lg hover:bg-shell-raised lg:hidden" aria-label="Close menu" onClick={() => setMenu(false)}><X aria-hidden="true" className="size-5" /></button></div>
      <div className="grid gap-2">
        <select aria-label="Workspace" className="shell-control font-semibold hover:border-shell-text" value={session.workspace_id} disabled={busy} onChange={event => { const target = workspaces.data?.find(item => item.id === event.target.value); if (target) void switchWorkspace(target.switch_token); }}>{(workspaces.data ?? [{ id: session.workspace_id, name: session.workspace_name }]).map(item => <option key={item.id} value={item.id}>{item.name}</option>)}</select>
        <SearchPalette key={session.workspace_id} />
      </div>
      <nav aria-label="Main" className="grid gap-6"><Places items={places} onGo={() => setMenu(false)} /><div><p className="mb-2 px-3 text-xs font-semibold text-shell-text">Workspace</p><Places items={settings} onGo={() => setMenu(false)} /><button className="nav-item mt-1 w-full" disabled={busy} onClick={() => { setError(''); setMenu(false); setNaming(true); }}><Plus aria-hidden="true" className="size-[18px]" />New workspace</button></div></nav>
      <div className="mt-auto flex items-center gap-2.5 border-t border-shell-line pt-4"><Avatar name={session.user.display_name} /><span className="min-w-0 flex-1 truncate text-sm font-medium" title={session.user.email}>{session.user.display_name} · {session.role}</span><button className="grid size-10 place-items-center rounded-lg text-shell-text hover:bg-shell-raised hover:text-white" aria-label="Sign out" title="Sign out" disabled={busy} onClick={() => { void logout(); }}><LogOut aria-hidden="true" className="size-[18px]" /></button></div>
    </header>
    <div id="content" tabIndex={-1} className="min-w-0 outline-none">{error && !naming && <Alert className="m-4">{error}</Alert>}<div key={session.workspace_id}>{children}</div></div>
    {naming && <Modal title="Create a workspace" onClose={() => setNaming(false)}><form className="grid gap-5" onSubmit={event => { void createWorkspace(event); }}><label>Name<input name="name" required maxLength={100} data-autofocus /><span className="hint">A workspace has its own members, projects and conversations.</span></label>{error && <Alert>{error}</Alert>}<div className="flex justify-end gap-3"><button type="button" className="secondary" onClick={() => setNaming(false)}>Cancel</button><button className="primary" disabled={busy}>Create workspace</button></div></form></Modal>}
  </div>;
}
