import { useState, type FormEvent } from 'react';
import { useQuery } from '@tanstack/react-query';
import { CalendarDays, Flag, FolderPlus, Plus, Sparkles } from 'lucide-react';
import { Link, useNavigate } from 'react-router-dom';
import { api, dataOrThrow } from './api/client';
import { useSession } from './auth-context';
import { day } from './format';
import { Alert, Empty, Loading, Modal } from './ui';

export function Projects() {
  const session = useSession(); const navigate = useNavigate(); const [error, setError] = useState(''); const [busy, setBusy] = useState(false); const [creating, setCreating] = useState(false);
  const query = useQuery({ queryKey: [session.workspace_id, 'projects'], queryFn: async () => dataOrThrow(await api.GET('/projects')) });
  const canWrite = session.role !== 'viewer';
  async function create(event: FormEvent<HTMLFormElement>) { event.preventDefault(); const form = new FormData(event.currentTarget); const due = String(form.get('launch_due')); setBusy(true); setError(''); try {
    const project = dataOrThrow(await api.POST('/projects', { body: { name: String(form.get('name')), description: String(form.get('description')), start: String(form.get('start')) + 'T00:00:00Z', launch_due: due ? due + 'T00:00:00Z' : null } })); navigate('/projects/' + project.id);
  } catch (error) { setError(error instanceof Error ? error.message : 'Could not create project'); } finally { setBusy(false); } }
  const actions = canWrite && <div className="flex flex-wrap gap-3"><Link className="secondary" to="/plans"><Sparkles aria-hidden="true" className="size-4" />Start from a brief</Link><button className="primary" onClick={() => { setError(''); setCreating(true); }}><Plus aria-hidden="true" className="size-4" />New project</button></div>;
  const empty = query.data?.length === 0;
  return <main className="page max-w-6xl">
    <div className="mb-8 flex flex-wrap items-end justify-between gap-5"><div><h1 className="page-title">Your projects</h1><p className="lede">Connect tasks, see what a delay changes, and review risk together.</p></div>{!empty && actions}</div>
    {query.isPending ? <Loading label="Loading projects…" /> : query.error ? <Alert>{query.error.message}</Alert> : empty ? <Empty icon={FolderPlus} title="Your first project starts here"><p>Add tasks yourself, or paste a rough brief and review the plan it turns into.</p>{actions}</Empty> : <div className="grid gap-5 md:grid-cols-2 xl:grid-cols-3">{query.data.map(project => <Link className="panel-link flex flex-col" key={project.id} to={'/projects/' + project.id}>
      <h2 className="section-title">{project.name}</h2><p className="mt-2 line-clamp-3 text-sm whitespace-pre-wrap text-ink-2">{project.description || 'No description yet.'}</p>
      <p className="mt-auto flex flex-wrap gap-x-5 gap-y-1 pt-6 text-[13px] font-medium text-ink-2"><span className="inline-flex items-center gap-1.5"><CalendarDays aria-hidden="true" className="size-4 text-brand" />Starts {day(project.start)}</span>{project.launch_due && <span className="inline-flex items-center gap-1.5"><Flag aria-hidden="true" className="size-4 text-slip" />Launch {day(project.launch_due)}</span>}</p>
    </Link>)}</div>}
    {creating && <Modal title="Create a project" onClose={() => setCreating(false)}><form className="grid gap-5 sm:grid-cols-2" onSubmit={event => { void create(event); }}>
      <label className="sm:col-span-2">Name<input name="name" required maxLength={200} data-autofocus /></label><label className="sm:col-span-2">Description<textarea name="description" rows={3} maxLength={4000} /></label>
      <label>Start (UTC)<input name="start" type="date" defaultValue={new Date().toISOString().slice(0, 10)} required /></label><label>Launch due (UTC, optional)<input name="launch_due" type="date" /></label>
      {error && <Alert className="sm:col-span-2">{error}</Alert>}<div className="flex justify-end gap-3 sm:col-span-2"><button type="button" className="secondary" onClick={() => setCreating(false)}>Cancel</button><button className="primary" disabled={busy}>Create project</button></div>
    </form></Modal>}
  </main>;
}
