import DOMPurify from 'dompurify';
import { Link } from 'react-router-dom';
import type { components } from './api/schema.gen';
export type ChatMessage = components['schemas']['ChatMessage'];
function plainText(value: string): string { return DOMPurify.sanitize(value, { ALLOWED_TAGS: [], ALLOWED_ATTR: [], RETURN_DOM_FRAGMENT: true })?.textContent ?? ''; }
export function MessageBody({ message }: { message: ChatMessage }) {
  if (message.deleted) return <p className="text-ink-3 italic">Message deleted</p>;
  const text = plainText(message.body); const parts = text.split(/(slipgraph:\/\/task\/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/gi);
  return <div className="whitespace-pre-wrap break-words">{parts.map((part, index) => { const task = message.task_links.find(item => part.toLowerCase() === 'slipgraph://task/' + item.id.toLowerCase()); return task ? <Link key={index} className="my-2 block max-w-md rounded-lg border border-line bg-canvas p-3 transition-colors hover:border-brand" to={'/projects/' + task.project_id + '?task=' + task.id}><span className="text-xs font-medium text-ink-2">Task · {task.status.replaceAll('_', ' ')}</span><strong className="block">{task.title}</strong></Link> : <span key={index}>{part}</span>; })}{message.mentions.map(member => <span key={member.id} className="mr-2 inline-block rounded bg-info-soft px-1.5 text-xs font-semibold text-info">@{member.name}</span>)}</div>;
}
