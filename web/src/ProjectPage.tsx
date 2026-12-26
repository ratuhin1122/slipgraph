import { useState, type FormEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronLeft, ChevronRight, Columns3, GanttChart, Pencil, Plus, Search, Table2, Trash2 } from 'lucide-react';
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom';
import { api, dataOrThrow, taskInput, type Project, type Task, type TaskImpact } from './api/client';
import { useSession } from './auth-context';
import { Kanban, TaskTable, Timeline } from './TaskViews';
import { ImpactPanel } from './AgentFeatures';
import { TaskDrawer } from './TaskDrawer';
import { day } from './format';
import { Alert, Confirm, Loading, Modal } from './ui';
const views = [{ mode: 'kanban', label: 'Kanban', icon: Columns3 }, { mode: 'table', label: 'Table', icon: Table2 }, { mode: 'timeline', label: 'Timeline / Gantt', icon: GanttChart }] as const;
export function ProjectPage() {
  const location = useLocation();
  return <ProjectContent key={location.key} />;
}
function ProjectContent() {
  const [searchParams] = useSearchParams(); const { projectId = '' } = useParams(); const session = useSession(); const cache = useQueryClient(); const navigate = useNavigate();
  const [view, setView] = useState<'kanban' | 'table' | 'timeline'>(() => searchParams.has('impact') ? 'timeline' : 'kanban'); const [search, setSearch] = useState(''); const [drawer, setDrawer] = useState<string | null>(() => searchParams.get('task')); const [error, setError] = useState(''); const [editing, setEditing] = useState<Project | null>(null); const [busy, setBusy] = useState(false); const [deleting, setDeleting] = useState(false);
  const key = [session.workspace_id, 'project', projectId]; const riskKey = [session.workspace_id, 'risk', projectId]; const membersKey = [session.workspace_id, 'members'];
  const board = useQuery({ queryKey: key, queryFn: async () => dataOrThrow(await api.GET('/projects/{projectId}', { params: { path: { projectId } } })), refetchInterval: 15_000 });
  const risk = useQuery({ queryKey: riskKey, queryFn: async () => dataOrThrow(await api.GET('/projects/{projectId}/risk', { params: { path: { projectId } } })), refetchInterval: query => query.state.data?.stale ? 1500 : 10_000 });
  const members = useQuery({ queryKey: membersKey, queryFn: async () => dataOrThrow(await api.GET('/members')) });
  const [impactId, setImpactId] = useState(() => searchParams.get('impact') ?? '');
  const [preview, setPreview] = useState(true);
  const scenarios = useQuery({ queryKey: [session.workspace_id, 'impacts', projectId], queryFn: async () => dataOrThrow(await api.GET('/projects/{projectId}/impacts', { params: { path: { projectId } } })), refetchInterval: 5000 });
  const scenario = scenarios.data?.find(run => run.id === impactId) ?? scenarios.data?.[0];
  const canWrite = session.role !== 'viewer';
  async function changed() { await Promise.all([cache.invalidateQueries({ queryKey: key }), cache.invalidateQueries({ queryKey: riskKey }), cache.invalidateQueries({ queryKey: [session.workspace_id, 'projects'] })]); }
  async function move(task: Task, status: Task['status']) { setBusy(true); setError(''); try { dataOrThrow(await api.PUT('/tasks/{taskId}', { params: { path: { taskId: task.id } }, body: { ...taskInput(task), status, version: task.version } })); await changed(); } catch (error) { setError(error instanceof Error ? error.message : 'Move failed'); } finally { setBusy(false); } }
  async function edit(event: FormEvent<HTMLFormElement>) { event.preventDefault(); if (!editing) return; const form = new FormData(event.currentTarget); const due = String(form.get('launch_due')); setBusy(true); setError(''); try { dataOrThrow(await api.PUT('/projects/{projectId}', { params: { path: { projectId } }, body: { name: String(form.get('name')), description: String(form.get('description')), start: String(form.get('start')) + 'T00:00:00Z', launch_due: due ? due + 'T00:00:00Z' : null, version: editing.version } })); await changed(); setEditing(null); } catch (error) { setError(error instanceof Error ? error.message : 'Update failed'); } finally { setBusy(false); } }
  async function remove() { if (!board.data) return; setBusy(true); setError(''); try { const result = await api.DELETE('/projects/{projectId}', { params: { path: { projectId } }, body: { version: board.data.project.version } }); if (result.error) throw new Error('Project changed or deletion was denied. Reload before retrying.'); await cache.invalidateQueries({ queryKey: [session.workspace_id, 'projects'] }); navigate('/projects'); } catch (error) { setDeleting(false); setError(error instanceof Error ? error.message : 'Delete failed'); } finally { setBusy(false); } }
  if (board.isPending) return <main className="page max-w-[1440px]"><Loading label="Loading project…" rows={4} /></main>;
  if (board.error || !board.data) return <main className="page max-w-2xl"><Alert>{board.error?.message ?? 'Project unavailable'}</Alert><Link className="link mt-5" to="/projects"><ChevronLeft aria-hidden="true" className="size-4" />Back to projects</Link></main>;
  const data = board.data; const assessment = risk.data?.assessment; const impacts = new Map<string, TaskImpact>(((view === 'timeline' && preview ? scenario?.result.assessment ?? assessment : assessment)?.tasks ?? []).map(item => [item.task_id, item])); const filtered = data.tasks.filter(task => task.title.toLowerCase().includes(search.toLowerCase())); const selected = data.tasks.find(task => task.id === drawer);
  const slip = assessment ? assessment.launch_slip_minutes / 1440 : 0; const atRisk = assessment?.tasks.filter(task => task.risk === 'high' || task.risk === 'medium').length ?? 0;
  const props = { members: members.data ?? [], tasks: filtered, impacts, onSelect: (task: Task) => setDrawer(task.id), canWrite: canWrite && !busy, onMove: (task: Task, status: Task['status']) => { void move(task, status); } };
  return <main className="page max-w-[1440px]">
    <Link to="/projects" className="link -ml-1 font-medium"><ChevronLeft aria-hidden="true" className="size-4" />All projects</Link>
    <div className="mt-3 flex flex-wrap items-start justify-between gap-5"><div className="min-w-0"><h1 className="page-title">{data.project.name}</h1><p className="lede whitespace-pre-wrap">{data.project.description}</p></div>{canWrite && <div className="flex gap-3"><button className="secondary" disabled={busy} onClick={() => { setError(''); setEditing(data.project); }}><Pencil aria-hidden="true" className="size-4" />Edit project</button><button className="primary" onClick={() => setDrawer('new')}><Plus aria-hidden="true" className="size-4" />New task</button></div>}</div>
    {error && !editing && <Alert className="mt-5">{error}</Alert>}
    <section aria-label="Schedule health" className="mt-7 overflow-hidden rounded-xl border border-line bg-surface shadow-card">
      <dl className="grid grid-cols-2 gap-px bg-line lg:grid-cols-4 [&>div]:bg-surface [&>div]:p-5 [&_dd]:mt-1 [&_dd]:text-2xl [&_dd]:font-bold [&_dd]:tracking-tight [&_dd]:tabular-nums [&_dt]:text-[13px] [&_dt]:font-medium [&_dt]:text-ink-2">
        <div className={slip > 0 ? 'bg-slip-soft!' : ''}><dt>Launch slip</dt><dd className={slip > 0 ? 'text-slip-strong' : ''}>{assessment ? slip.toFixed(1) + ' days' : '—'}</dd></div>
        <div><dt>Forecast finish (UTC)</dt><dd>{assessment ? day(assessment.forecast_finish) : 'Computing…'}</dd></div>
        <div><dt>At risk</dt><dd className={atRisk ? 'text-danger' : ''}>{assessment ? atRisk : '—'}</dd></div>
        <div><dt>Tasks</dt><dd>{data.tasks.length}</dd></div>
      </dl>
      {assessment && assessment.critical_path.length > 0 && <div className="flex flex-wrap items-center gap-x-1.5 gap-y-2 border-t border-line px-5 py-4 text-sm"><h2 className="mr-2 text-[13px] font-medium text-ink-2">Critical path</h2>{assessment.critical_path.map((id, index) => <span key={id} className="inline-flex items-center gap-1.5 font-semibold">{index > 0 && <ChevronRight aria-hidden="true" className="size-4 text-ink-3" />}{data.tasks.find(task => task.id === id)?.title ?? 'Unavailable task'}</span>)}</div>}
    </section>
    <p role="status" className="hint mt-2.5">{risk.error ? 'Risk service unavailable: ' + risk.error.message : risk.data?.stale || !assessment ? 'Risk assessment updating…' : 'Risk assessment v' + (risk.data?.version ?? 0) + ' · ' + assessment.algorithm_version}</p>
    <div className="mt-7 mb-5 flex flex-wrap items-center gap-3"><div className="segments max-w-full overflow-x-auto">{views.map(({ mode, label, icon: Icon }) => <button key={mode} className={view === mode ? 'segment active' : 'segment'} aria-pressed={view === mode} onClick={() => setView(mode)}><Icon aria-hidden="true" className="size-4" />{label}</button>)}</div><span className="hint ml-auto tabular-nums">{filtered.length} matching</span><div className="relative w-full sm:w-64"><Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-ink-3" /><input className="pl-9" aria-label="Filter tasks" placeholder="Find a task…" value={search} onChange={event => setSearch(event.target.value)} /></div></div>
    {view === 'table' && filtered.length > 300 && <p className="hint mb-3">Showing the first 300 matching tasks. Filter to narrow the list.</p>}
    {view === 'timeline' && scenarios.error && <Alert className="mb-5">Message impact scenarios unavailable.</Alert>}
    {view === 'timeline' && scenario && <><div className="panel flex flex-wrap items-end gap-x-8 gap-y-4"><label className="w-full sm:w-72">Message scenario<select value={scenario.id} onChange={event => setImpactId(event.target.value)}>{scenarios.data?.map(run => <option key={run.id} value={run.id}>{run.result.detection?.days} day delay · {run.id.slice(-8)}</option>)}</select></label><label className="flex min-h-11 items-center gap-3"><input type="checkbox" className="size-5" checked={preview} onChange={event => setPreview(event.target.checked)} />Preview proposed impact on timeline</label></div><ImpactPanel run={scenario} graphVersion={data.project.graph_version} /></>}
    {view === 'kanban' ? <Kanban {...props} /> : view === 'table' ? <TaskTable {...props} /> : <Timeline {...props} dependencies={data.dependencies} launchDue={data.project.launch_due} />}
    {canWrite && <button className="quiet-danger mt-10 -ml-3" disabled={busy} onClick={() => setDeleting(true)}><Trash2 aria-hidden="true" className="size-4" />Delete project</button>}
    {drawer && (drawer === 'new' || selected) && <TaskDrawer key={drawer} task={selected ?? null} board={data} members={members.data ?? []} canWrite={canWrite} onClose={() => setDrawer(null)} onChanged={changed} />}
    {deleting && <Confirm title="Delete this project?" action="Yes, delete it" busy={busy} onConfirm={() => { void remove(); }} onClose={() => setDeleting(false)}>{data.project.name} and its tasks will be hidden from everyone. Their history is kept.</Confirm>}
    {editing && <Modal title="Edit project" onClose={() => setEditing(null)}><form className="grid gap-5 sm:grid-cols-2" onSubmit={event => { void edit(event); }}><label className="sm:col-span-2">Name<input name="name" required maxLength={200} defaultValue={editing.name} data-autofocus /></label><label className="sm:col-span-2">Description<textarea name="description" rows={4} maxLength={4000} defaultValue={editing.description} /></label><label>Start (UTC)<input name="start" type="date" required defaultValue={editing.start.slice(0, 10)} /></label><label>Launch due (UTC)<input name="launch_due" type="date" defaultValue={editing.launch_due?.slice(0, 10) ?? ''} /></label>{error && <Alert className="sm:col-span-2">{error}</Alert>}<div className="flex justify-end gap-3 sm:col-span-2"><button type="button" className="secondary" onClick={() => setEditing(null)}>Cancel</button><button className="primary" disabled={busy}>Save project</button></div></form></Modal>}
  </main>;
}
