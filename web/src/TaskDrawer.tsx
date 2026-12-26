import { useState, type FormEvent } from 'react';
import { Link2, TimerReset, Trash2, X } from 'lucide-react';
import { api, dataOrThrow, taskInput, type Board, type Member, type Task, type TaskInput } from './api/client';
import { statuses, statusName } from './task-model';
import { Alert, Confirm, Modal } from './ui';
type Props = { task: Task | null; board: Board; members: Member[]; canWrite: boolean; onClose: () => void; onChanged: () => Promise<void> };
export function TaskDrawer({ task, board, members, canWrite, onClose, onChanged }: Props) {
  const [draft, setDraft] = useState<TaskInput>(() => task ? taskInput(task) : { title: '', description: '', status: 'todo', owner_id: null, start: board.project.start, due: board.project.launch_due ?? board.project.start, estimate_minutes: 120, milestone: false });
  const [version, setVersion] = useState(task?.version ?? 0); const [error, setError] = useState(''); const [busy, setBusy] = useState(false); const [blocker, setBlocker] = useState(''); const [deleting, setDeleting] = useState(false); const [days, setDays] = useState(task?.reported_delay_days ?? 1);
  async function save(event: FormEvent) { event.preventDefault(); setError('');
    if (draft.due.slice(0, 10) < draft.start.slice(0, 10)) { setError('The due date must be on or after the start date.'); return; }
    // The fields show days, but stored dates also carry a time. On the same day the due time may not come first.
    const input = { ...draft, due: Date.parse(draft.due) < Date.parse(draft.start) ? draft.start : draft.due };
    setBusy(true); try { if (task) dataOrThrow(await api.PUT('/tasks/{taskId}', { params: { path: { taskId: task.id } }, body: { ...input, version } })); else dataOrThrow(await api.POST('/projects/{projectId}/tasks', { params: { path: { projectId: board.project.id } }, body: input })); await onChanged(); onClose(); } catch (error) { setError(error instanceof Error ? error.message : 'Save failed'); } finally { setBusy(false); } }
  async function remove() { if (!task) return; setBusy(true); setError(''); try { const result = await api.DELETE('/tasks/{taskId}', { params: { path: { taskId: task.id } }, body: { version } }); if (result.error) throw new Error(result.response.status === 409 ? 'Task changed. Reload before deleting.' : 'Delete denied'); await onChanged(); onClose(); } catch (error) { setDeleting(false); setError(error instanceof Error ? error.message : 'Delete failed'); } finally { setBusy(false); } }
  async function dependency(removeId?: string) { if (!task) return; setBusy(true); setError(''); try { const next = removeId ? dataOrThrow(await api.DELETE('/tasks/{taskId}/dependencies/{blockerId}', { params: { path: { taskId: task.id, blockerId: removeId } }, body: { version } })) : dataOrThrow(await api.POST('/tasks/{taskId}/dependencies', { params: { path: { taskId: task.id } }, body: { version, blocker_id: blocker } })); setVersion(next.version); setBlocker(''); await onChanged(); } catch (error) { setError(error instanceof Error ? error.message : 'Dependency rejected'); } finally { setBusy(false); } }
  async function delay(event: FormEvent) { event.preventDefault(); if (!task) return; setBusy(true); setError(''); try { const next = dataOrThrow(await api.POST('/tasks/{taskId}/delay', { params: { path: { taskId: task.id } }, body: { version, days } })); setVersion(next.version); await onChanged(); } catch (error) { setError(error instanceof Error ? error.message : 'Delay report failed'); } finally { setBusy(false); } }
  const blockers = board.dependencies.filter(edge => edge.task_id === task?.id);
  const open = task && task.status !== 'done' && task.status !== 'cancelled';
  return <Modal side title={task ? 'Task details' : 'New task'} onClose={onClose}>
    <form className="grid gap-5" onSubmit={event => { void save(event); }}><fieldset disabled={!canWrite || busy} className="grid gap-5">
      <label>Title<input required maxLength={200} value={draft.title} data-autofocus={task ? undefined : true} onChange={event => setDraft({ ...draft, title: event.target.value })} /></label>
      <label>Description<textarea rows={4} maxLength={32000} value={draft.description} onChange={event => setDraft({ ...draft, description: event.target.value })} /></label>
      <div className="grid gap-5 sm:grid-cols-2">
        <label>Status<select value={draft.status} onChange={event => { const status = statuses.find(status => status === event.target.value); if (status) setDraft({ ...draft, status }); }}>{statuses.map(status => <option key={status} value={status}>{statusName[status]}</option>)}</select></label>
        <label>Owner<select value={draft.owner_id ?? ''} onChange={event => setDraft({ ...draft, owner_id: event.target.value || null })}><option value="">Unassigned</option>{members.map(member => <option key={member.id} value={member.id}>{member.display_name}</option>)}</select></label>
        <label>Start (UTC)<input type="date" required value={draft.start.slice(0, 10)} onChange={event => setDraft({ ...draft, start: event.target.value ? event.target.value + 'T00:00:00Z' : '' })} /></label>
        <label>Due (UTC)<input type="date" required value={draft.due.slice(0, 10)} onChange={event => setDraft({ ...draft, due: event.target.value ? event.target.value + 'T00:00:00Z' : '' })} /></label>
        <label>Estimate (hours)<input type="number" min={draft.milestone ? 0 : 0.25} max={87600} step="0.25" required value={draft.estimate_minutes / 60} onChange={event => setDraft({ ...draft, estimate_minutes: Math.round(Number(event.target.value) * 60) })} /></label>
        <label className="flex min-h-11 items-center gap-3 self-end"><input type="checkbox" className="size-5" checked={draft.milestone} onChange={event => setDraft({ ...draft, milestone: event.target.checked })} />Milestone</label>
      </div></fieldset>
      {error && <Alert>{error}</Alert>}
      {canWrite && <button className="primary" disabled={busy}>{busy ? 'Saving…' : 'Save task'}</button>}
    </form>
    {task && <>
      <section className="mt-8 border-t border-line pt-6"><h3 className="flex items-center gap-2 font-bold"><Link2 aria-hidden="true" className="size-4 text-brand" />Blocked by</h3>
        {blockers.length === 0 ? <p className="hint mt-2">Nothing blocks this task.</p> : <ul className="mt-3 grid gap-2">{blockers.map(edge => { const title = board.tasks.find(task => task.id === edge.blocker_id)?.title ?? 'Unavailable task'; return <li key={edge.blocker_id} className="flex min-h-11 items-center justify-between gap-3 rounded-lg bg-canvas pr-1 pl-4 text-sm font-medium">{title}{canWrite && <button className="icon-button hover:text-danger" aria-label={'Remove ' + title} disabled={busy} onClick={() => { void dependency(edge.blocker_id); }}><X aria-hidden="true" className="size-4" /></button>}</li>; })}</ul>}
        {canWrite && <div className="mt-4 flex gap-2"><select aria-label="Blocker task" value={blocker} disabled={busy} onChange={event => setBlocker(event.target.value)}><option value="">Choose a task</option>{board.tasks.filter(other => other.id !== task.id && other.status !== 'cancelled' && !blockers.some(edge => edge.blocker_id === other.id)).map(other => <option key={other.id} value={other.id}>{other.title}</option>)}</select><button className="secondary shrink-0" disabled={busy || !blocker} onClick={() => { void dependency(); }}>Add dependency</button></div>}
      </section>
      {canWrite && open && <section className="mt-8 rounded-xl bg-slip-soft p-5"><h3 className="flex items-center gap-2 font-bold"><TimerReset aria-hidden="true" className="size-4 text-slip-strong" />Report a forecast delay</h3><p className="mt-2 text-sm text-ink-2">Set the total calendar-day delay against this task's baseline. Downstream dates stay unchanged; the risk assessment shows their forecast.</p><form className="mt-4 flex items-end gap-3" onSubmit={event => { void delay(event); }}><label className="w-32">Delay (days)<input type="number" min="0" max="3650" required value={days} onChange={event => setDays(Number(event.target.value))} /></label><button className="secondary" disabled={busy}>Report delay</button></form></section>}
      {canWrite && <div className="mt-8 border-t border-line pt-4"><button className="quiet-danger -ml-3" disabled={busy} onClick={() => setDeleting(true)}><Trash2 aria-hidden="true" className="size-4" />Delete task</button></div>}
    </>}
    {deleting && <Confirm title="Delete this task?" action="Delete task" busy={busy} onConfirm={() => { void remove(); }} onClose={() => setDeleting(false)}>It disappears from the project. Its history is kept.</Confirm>}
  </Modal>;
}
