import { expect, test, type Browser, type Page } from '@playwright/test';

// One team's story, told by three people in their own browsers. The steps build on each
// other, so a failure stops the rest. Everything asserted is something a user can see.
test.describe.configure({ mode: 'serial' });

const run = Date.now().toString(36);
const password = 'correct horse battery staple';
let owner: Page;
let guest: Page;
let outsider: Page;
let projectUrl = '';

async function newPerson(browser: Browser): Promise<Page> {
  const context = await browser.newContext();
  return context.newPage();
}

async function signUp(page: Page, name: string, workspace: string) {
  await page.goto('/signup');
  await page.getByLabel('Your name').fill(name);
  await page.getByLabel('Workspace name').fill(workspace);
  await page.getByLabel('Email').fill(`${name.toLowerCase()}-${run}@example.com`);
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Create account' }).click();
  await expect(page.getByRole('heading', { name: 'Your projects' })).toBeVisible();
}

test.beforeAll(async ({ browser }) => {
  owner = await newPerson(browser);
  guest = await newPerson(browser);
  outsider = await newPerson(browser);
});

test('sign up, sign out and sign in', async () => {
  await signUp(owner, 'Olivia', 'Personal');
  await expect(owner.getByText('Olivia · admin')).toBeVisible();
  await owner.getByRole('button', { name: 'Sign out' }).click();
  await expect(owner).toHaveURL(/\/login$/);

  await owner.getByLabel('Email').fill(`olivia-${run}@example.com`);
  await owner.getByLabel('Password').fill('not my password');
  await owner.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(owner.getByRole('alert')).toHaveText('authentication required');

  await owner.getByLabel('Password').fill(password);
  await owner.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(owner).toHaveURL(/\/projects$/);
});

test('create a workspace', async () => {
  await owner.getByRole('button', { name: 'New workspace' }).click();
  await owner.getByRole('dialog').getByLabel('Name').fill('Launch team');
  await owner.getByRole('button', { name: 'Create workspace' }).click();
  await expect(owner.getByLabel('Workspace', { exact: true }).locator('option:checked')).toHaveText('Launch team');
  await expect(owner.getByRole('heading', { name: 'Your projects' })).toBeVisible();
});

test('invite a teammate, who accepts', async () => {
  await owner.getByRole('link', { name: 'Members' }).click();
  await owner.getByLabel('Email').fill(`gus-${run}@example.com`);
  await owner.getByRole('button', { name: 'Create invite' }).click();
  const link = await owner.getByLabel('Invitation link').inputValue();

  await signUp(guest, 'Gus', 'Gus alone');
  await guest.goto(link);
  await guest.getByRole('button', { name: 'Accept invitation' }).click();
  await expect(guest.getByLabel('Workspace', { exact: true }).locator('option:checked')).toHaveText('Launch team');
  await expect(guest.getByText('Gus · member')).toBeVisible();

  await owner.reload();
  await expect(owner.getByRole('cell', { name: 'Gus', exact: true })).toBeVisible();
});

test('turn a brief into a plan and approve it', async () => {
  await owner.goto('/plans');
  await owner.getByLabel('Project brief').fill('Launch on 2030-01-03. Backend API first, then the frontend, then launch.');
  await owner.getByRole('button', { name: 'Propose a plan' }).click();
  await expect(owner.getByRole('heading', { name: 'Plan request: completed' })).toBeVisible();

  // Nothing exists until a person approves.
  await guest.goto('/projects');
  await expect(guest.getByRole('heading', { name: 'Your projects' })).toBeVisible();
  await expect(guest.getByText('Demo launch plan')).toHaveCount(0);

  await owner.getByRole('link', { name: 'Review the complete plan' }).click();
  await owner.getByRole('button', { name: 'Approve these changes' }).click();
  await expect(owner.getByText('executed', { exact: true })).toBeVisible();

  await owner.getByRole('link', { name: 'Projects', exact: true }).click();
  await owner.getByRole('link', { name: /Demo launch plan/ }).click();
  await expect(owner.getByRole('heading', { name: 'Demo launch plan' })).toBeVisible();
  await expect(owner.getByRole('button', { name: 'Backend API' })).toBeVisible();
  projectUrl = owner.url();
});

test('report a delay in chat and see its impact on the timeline', async () => {
  await owner.getByRole('link', { name: 'Chat' }).click();
  await owner.getByLabel('New channel name').fill('planning');
  await owner.getByRole('button', { name: 'Create channel' }).click();
  await expect(owner.getByRole('heading', { name: /planning/ })).toBeVisible();
  await owner.getByRole('textbox', { name: 'Message' }).fill('Backend API will slip 3 days');
  await owner.getByRole('button', { name: 'Send' }).click();

  const notice = owner.getByLabel('Slipgraph impact');
  await expect(notice.getByText('Launch milestone flagged as at risk.')).toBeVisible();
  await notice.getByRole('link', { name: 'View timeline impact' }).click();
  await expect(owner.getByRole('button', { name: 'Timeline / Gantt' })).toHaveAttribute('aria-pressed', 'true');
  const impact = owner.getByLabel('Proposed schedule impact');
  await expect(impact.getByText('Launch milestone at risk · 3.0 days forecast slip')).toBeVisible();
  await expect(impact.getByRole('row', { name: /Backend API.*2030-01-04 → 2030-01-07/ })).toBeVisible();
  await expect(impact.getByRole('row', { name: /Launch/ })).toBeVisible();
});

test('approve one change and reject another', async () => {
  await owner.getByRole('link', { name: 'Proposals', exact: true }).click();
  const pending = owner.getByRole('article').filter({ has: owner.getByRole('button', { name: 'Approve these changes' }) });
  await expect(pending).toHaveCount(3);

  // Frontend integration is the only change from 4 to 8 January.
  const frontend = pending.filter({ hasText: '2030-01-04' }).filter({ hasText: '2030-01-08' });
  await expect(frontend.getByRole('button', { name: 'Reject' })).toBeDisabled();
  await frontend.getByLabel('Reason for rejecting').fill('We will add people instead');
  await frontend.getByRole('button', { name: 'Reject' }).click();
  await expect(owner.getByText('Rejected: We will add people instead')).toBeVisible();
  await expect(pending).toHaveCount(2);

  await pending.last().getByRole('button', { name: 'Approve these changes' }).click();
  await expect(pending).toHaveCount(1);
  await expect(owner.getByText('executed', { exact: true })).toHaveCount(2);
});

test('ask a question and open a cited source', async () => {
  await owner.getByRole('button', { name: /Search \/ Ask/ }).click();
  await owner.getByRole('radio', { name: 'Ask' }).check();
  await owner.getByLabel('Search query').fill('Backend API');
  await owner.getByRole('button', { name: 'Ask with citations' }).click();
  const answer = owner.getByLabel('Answer');
  await expect(answer.getByText(/Demo retrieved excerpt:/)).toBeVisible();
  await answer.getByRole('link').first().click();
  await expect(owner).toHaveURL(/\/(projects|chat)\/[0-9a-f-]{36}\?/);
});

test('the audit record is intact, for admins only', async () => {
  // There is no audit page yet; this address is what an admin can open today.
  await owner.goto('/api/audit/verify');
  await expect(owner.locator('body')).toContainText('"valid":true');
  await guest.goto('/api/audit/verify');
  await expect(guest.locator('body')).toContainText('not permitted');
});

test('someone from another workspace sees none of it', async () => {
  await signUp(outsider, 'Oscar', 'Other company');
  await expect(outsider.getByLabel('Workspace', { exact: true }).locator('option')).toHaveText(['Other company']);
  await expect(outsider.getByText('Demo launch plan')).toHaveCount(0);

  await outsider.goto(projectUrl);
  await expect(outsider.getByRole('alert')).toHaveText('not found');
  await expect(outsider.getByText('Demo launch plan')).toHaveCount(0);

  await outsider.goto('/proposals');
  await expect(outsider.getByRole('heading', { name: 'No proposals yet' })).toBeVisible();

  await outsider.goto('/chat');
  await expect(outsider.getByRole('heading', { name: 'Chat' })).toBeVisible();
  await expect(outsider.getByText('planning')).toHaveCount(0);

  await outsider.getByRole('button', { name: /Search \/ Ask/ }).click();
  await outsider.getByLabel('Search query').fill('Backend API');
  await outsider.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(outsider.getByText('No matching visible objects. New content may still be indexing.')).toBeVisible();
});
