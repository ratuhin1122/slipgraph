import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { expect, test, vi } from 'vitest';
import { TaskDrawer } from './TaskDrawer';
import type { Board } from './api/client';

// The project starts at 09:00, a time the date fields never show.
const board: Board = { project: { id: 'p', name: 'Launch', description: '', start: '2030-01-07T09:00:00Z', launch_due: '2030-02-08T09:00:00Z', version: 1, graph_version: 1 }, tasks: [], dependencies: [] };
const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } });
function open(saved: (body: unknown) => void) {
  vi.mocked(fetch).mockImplementation(async input => { const request = input instanceof Request ? input : new Request(input); if (request.url.endsWith('/csrf')) return json({ csrf_token: 'x'.repeat(43) }); saved(await request.json()); return json({ id: 't' }); });
  render(<TaskDrawer task={null} board={board} members={[]} canWrite onClose={vi.fn()} onChanged={async () => {}} />);
  fireEvent.change(screen.getByLabelText('Title'), { target: { value: 'Test' } });
}

test('a task can start and finish on the project start day', async () => {
  const saved = vi.fn(); open(saved);
  fireEvent.change(screen.getByLabelText('Due (UTC)'), { target: { value: '2030-01-07' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save task' }));
  await waitFor(() => expect(saved).toHaveBeenCalledWith(expect.objectContaining({ start: '2030-01-07T09:00:00Z', due: '2030-01-07T09:00:00Z' })));
});

test('a due date before the start is explained and not sent', async () => {
  const saved = vi.fn(); open(saved);
  fireEvent.change(screen.getByLabelText('Due (UTC)'), { target: { value: '2030-01-06' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save task' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('The due date must be on or after the start date.');
  expect(saved).not.toHaveBeenCalled();
});
