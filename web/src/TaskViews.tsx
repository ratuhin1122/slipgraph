import { useState, type DragEvent } from 'react';
import { CalendarDays, CalendarRange, CircleAlert, Diamond, TriangleAlert } from 'lucide-react';
import type { Board, Member, Task, TaskImpact } from './api/client';
import { day, shortDay } from './format';
import { statuses, statusDot, statusName } from './task-model';
import { Avatar, Empty } from './ui';

export function RiskBadge({ impact }: { impact: TaskImpact | undefined }) {
  if (!impact || impact.risk === 'none') return <span className="text-xs text-ink-3">No new risk</span>;
  const color = impact.risk === 'high' ? 'bg-danger-soft text-danger' : impact.risk === 'medium' ? 'bg-slip-soft text-slip-strong' : 'bg-info-soft text-info';
  const Icon = impact.risk === 'high' ? CircleAlert : TriangleAlert;
  return <span className={'badge ' + color}><Icon aria-hidden="true" className="size-3.5" /><span className="inline-block first-letter:uppercase">{impact.risk} risk{impact.critical ? ' · critical' : ''}</span></span>;
}
function Status({ status }: { status: Task['status'] }) { return <span className="inline-flex items-center gap-2 whitespace-nowrap"><span aria-hidden="true" className={'size-2.5 rounded-full ' + statusDot[status]} />{statusName[status]}</span>; }
function Milestone() { return <Diamond aria-label="Milestone" className="mr-1.5 inline size-3.5 -translate-y-px fill-slip text-slip" />; }

type Props = { tasks: Task[]; impacts: Map<string, TaskImpact>; onSelect: (task: Task) => void; canWrite: boolean; onMove: (task: Task, status: Task['status']) => void; members?: Member[] };
export function Kanban({ tasks, impacts, onSelect, canWrite, onMove, members = [] }: Props) {
  const [over, setOver] = useState<Task['status'] | null>(null); const [dragging, setDragging] = useState('');
  function drop(event: DragEvent, status: Task['status']) { event.preventDefault(); setOver(null); if (!canWrite) return; const task = tasks.find(task => task.id === event.dataTransfer.getData('text/plain')); if (task && task.status !== status) onMove(task, status); }
  return <div className="-mx-4 overflow-x-auto px-4 pb-3 sm:-mx-8 sm:px-8"><div className="grid min-w-[1080px] grid-cols-5 gap-4">{statuses.map(status => { const column = tasks.filter(task => task.status === status); return <section key={status} className={'min-h-96 rounded-xl p-2.5 transition-colors ' + (over === status ? 'bg-brand-soft outline-2 outline-brand' : 'bg-sunken')} aria-label={statusName[status]} onDragOver={event => { if (canWrite) { event.preventDefault(); setOver(status); } }} onDragLeave={event => { if (!(event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget))) setOver(null); }} onDrop={event => drop(event, status)}>
    <h2 className="flex items-center justify-between px-1.5 pt-1 pb-3 text-sm font-bold"><Status status={status} /><span className="text-[13px] font-semibold text-ink-2 tabular-nums">{column.length}</span></h2>
    <div className="-m-1 max-h-[72dvh] overflow-y-auto overscroll-y-contain p-1">{column.slice(0, 100).map(task => { const owner = members.find(member => member.id === task.owner_id)?.display_name; return <button key={task.id} className={'mb-2.5 block w-full rounded-lg border border-line bg-surface p-3.5 text-left shadow-card transition duration-150 hover:border-brand hover:shadow-lift ' + (canWrite ? 'active:cursor-grabbing ' : '') + (dragging === task.id ? 'opacity-40' : '')} onClick={() => onSelect(task)} draggable={canWrite} onDragStart={event => { event.dataTransfer.setData('text/plain', task.id); setDragging(task.id); }} onDragEnd={() => { setDragging(''); setOver(null); }}>
      <span className="block text-sm leading-snug font-semibold">{task.milestone && <Milestone />}{task.title}</span>
      <span className="mt-2.5 block"><RiskBadge impact={impacts.get(task.id)} /></span>
      <span className="mt-3 flex min-h-8 items-center justify-between text-xs font-medium text-ink-2"><span className="inline-flex items-center gap-1.5"><CalendarDays aria-hidden="true" className="size-3.5" />Due {shortDay(task.due)}</span>{owner && <Avatar name={owner} title={owner} />}</span>
    </button>; })}
    </div>{column.length === 0 && <p className="rounded-lg border border-dashed border-line-strong px-3 py-6 text-center text-xs text-ink-2">{canWrite ? 'Drag a task here' : 'No tasks'}</p>}
    {column.length > 100 && <p className="p-2 text-xs text-ink-2">Filter to see the remaining tasks.</p>}
  </section>; })}</div></div>;
}

export function TaskTable({ tasks, impacts, onSelect }: Props) {
  if (!tasks.length) return <Empty icon={CalendarRange} title="No tasks to show"><p>Add a task, or clear the filter.</p></Empty>;
  return <div className="table-frame"><table><thead><tr><th>Task</th><th>Status</th><th>Start (UTC)</th><th>Due (UTC)</th><th className="text-right">Estimate</th><th>Risk / float consumed</th></tr></thead><tbody>{tasks.slice(0, 300).map(task => { const impact = impacts.get(task.id); return <tr key={task.id} className="transition-colors hover:bg-canvas"><td><button className="min-h-6 text-left font-semibold hover:text-brand hover:underline" onClick={() => onSelect(task)}>{task.milestone && <Milestone />}{task.title}</button></td><td><Status status={task.status} /></td><td className="whitespace-nowrap tabular-nums">{day(task.start)}</td><td className="whitespace-nowrap tabular-nums">{day(task.due)}</td><td className="text-right tabular-nums">{task.estimate_minutes / 60}h</td><td><RiskBadge impact={impact} />{impact && impact.slack_consumed_minutes > 0 && <span className="ml-2 text-xs text-ink-2 tabular-nums">{(impact.slack_consumed_minutes / 60).toFixed(1)}h</span>}</td></tr>; })}</tbody></table></div>;
}

const left = 250; const right = 1130; const top = 48; const rowHeight = 46;
function Key({ swatch, children }: { swatch: string; children: string }) { return <span className="inline-flex items-center gap-2"><span aria-hidden="true" className={'w-5 rounded-full ' + swatch} />{children}</span>; }
export function Timeline({ tasks, impacts, onSelect, dependencies, launchDue }: Props & { dependencies: Board['dependencies']; launchDue: string | null }) {
  const visible = tasks.slice(0, 200); if (!visible.length) return <Empty icon={CalendarRange} title="No timeline yet"><p>Add tasks to see the dependency timeline.</p></Empty>;
  // A task finished ahead of its planned window stays drawn at its plan, so one early finish cannot squash the scale.
  const early = (task: Task) => { const impact = impacts.get(task.id); return task.status === 'done' && !!impact && Date.parse(impact.earliest_finish) < Date.parse(task.start); };
  const position = (task: Task) => { const impact = early(task) ? undefined : impacts.get(task.id); return { start: Date.parse(impact?.earliest_start ?? task.start), finish: Date.parse(impact?.earliest_finish ?? task.due), plannedStart: Date.parse(impact?.baseline_start ?? task.start), plannedFinish: Date.parse(impact?.baseline_finish ?? task.due) }; };
  const places = visible.map(position);
  const first = Math.min(...places.flatMap(place => [place.start, place.plannedStart])); const last = Math.max(...places.flatMap(place => [place.finish, place.plannedFinish]), launchDue ? Date.parse(launchDue) : first + 86_400_000); const span = Math.max(last - first, 86_400_000);
  const x = (value: number) => left + ((value - first) / span) * (right - left); const row = new Map(visible.map((task, index) => [task.id, index])); const step = Math.max(1, Math.ceil(span / 86_400_000 / 6)) * 86_400_000; const ticks = Array.from({ length: Math.floor(span / step) + 1 }, (_, index) => first + index * step); const height = visible.length * rowHeight + top + 8;
  return <div className="rounded-xl border border-line bg-surface shadow-card"><div className="overflow-x-auto"><svg role="img" aria-label="Task timeline with finish-to-start dependency arrows" viewBox={'0 0 1180 ' + height} className="block w-full min-w-[960px]">
    <defs><marker id="dependency-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse"><path d="M0 0L10 5L0 10z" className="fill-ink-3" /></marker></defs>
    {visible.map((task, index) => index % 2 === 0 && <rect key={task.id} x="0" y={top + index * rowHeight} width="1180" height={rowHeight} className="fill-canvas" />)}
    {ticks.map(tick => <g key={tick}><line x1={x(tick)} x2={x(tick)} y1="32" y2={height} className="stroke-line" /><text x={x(tick)} y="22" className="fill-ink-2 text-[12px] font-medium" textAnchor="middle">{shortDay(tick)}</text></g>)}
    {launchDue && <g><line x1={x(Date.parse(launchDue))} x2={x(Date.parse(launchDue))} y1="30" y2={height} className="stroke-slip" strokeWidth="2" strokeDasharray="5 4" /><title>Launch due {launchDue.slice(0, 10)}</title></g>}
    {dependencies.map(edge => { const from = row.get(edge.blocker_id); const to = row.get(edge.task_id); if (from === undefined || to === undefined) return null; const blocker = places[from]; const dependent = places[to]; if (!blocker || !dependent) return null; const a = x(blocker.finish); const b = x(dependent.start); const middle = top + rowHeight / 2; const y1 = middle + from * rowHeight; const y2 = middle + to * rowHeight; const turn = y1 + (y2 > y1 ? 1 : -1) * rowHeight / 2; const path = b >= a + 24 ? 'H' + (a + 12) + 'V' + y2 + 'H' + b : 'H' + (a + 10) + 'V' + turn + 'H' + (b - 12) + 'V' + y2 + 'H' + b; return <path key={edge.task_id + edge.blocker_id} d={'M' + a + ' ' + y1 + path} markerEnd="url(#dependency-arrow)" className="fill-none stroke-ink-3" strokeWidth="1.3" strokeLinejoin="round" />; })}
    {visible.map((task, index) => { const p = places[index] ?? position(task); const impact = impacts.get(task.id); const y = top + index * rowHeight; const moved = p.finish !== p.plannedFinish || p.start !== p.plannedStart; const width = Math.max(8, x(p.finish) - x(p.start)); return <g key={task.id} role="button" tabIndex={0} aria-label={'Open ' + task.title} onClick={() => onSelect(task)} onKeyDown={event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); onSelect(task); } }} className="group cursor-pointer">
      <rect x="0" y={y} width={left - 14} height={rowHeight} className="fill-transparent" /><text x="20" y={y + 28} className="fill-ink text-[13px] font-semibold group-hover:fill-brand">{task.title.length > 28 ? task.title.slice(0, 27) + '…' : task.title}</text>
      <rect x={x(p.start)} y={y + 11} width={width} height="22" rx="6" className={(impact?.risk === 'high' ? 'fill-rose-500' : impact?.risk === 'medium' ? 'fill-amber-500' : 'fill-brand') + ' transition-opacity group-hover:opacity-85'} />
      {moved && <rect x={x(p.plannedStart)} y={y + 37} width={Math.max(8, x(p.plannedFinish) - x(p.plannedStart))} height="4" rx="2" className="fill-line-strong" />}
      <title>{task.title + ' · ' + statusName[task.status] + (impact?.critical ? ' · critical path' : '') + (early(task) ? ' · finished early, ' + impact?.earliest_finish.slice(0, 10) : '') + (moved ? ' · planned ' + new Date(p.plannedFinish).toISOString().slice(0, 10) + ', now ' + new Date(p.finish).toISOString().slice(0, 10) : '')}</title>
      {task.milestone && <path d={'M' + (x(p.finish) + 14) + ' ' + (y + 14) + 'l8 8l-8 8l-8 -8z'} className="fill-slip" />}
    </g>; })}
  </svg></div><div className="flex flex-wrap gap-x-6 gap-y-2 border-t border-line px-5 py-4 text-[13px] font-medium text-ink-2"><Key swatch="h-2.5 bg-brand">On track</Key><Key swatch="h-2.5 bg-amber-500">Medium risk</Key><Key swatch="h-2.5 bg-rose-500">High risk</Key><Key swatch="h-1 bg-line-strong">Original dates</Key>{launchDue && <Key swatch="h-0 border-t-2 border-dashed border-slip">Launch due</Key>}</div><p className="hint px-5 pb-4">Forecast dates use calendar days and UTC. Up to 200 filtered tasks are shown; only arrows between visible tasks appear.</p></div>;
}
