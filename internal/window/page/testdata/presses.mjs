// The page as it is, with presses in it while its state changes.
import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import { all, open, text } from './dom.mjs';

const { settings } = JSON.parse(readFileSync(new URL('products-state.json', import.meta.url), 'utf8'));
const agent = (id, more) => ({ id, name: id, doing: { text: 'Working' }, chat: true, ...more });
const home = (agents, more) => ({ name: 'sam-desktop', line: '', status: { text: 'Connected' }, products: [{ name: 'Shop', agents }], settings: structuredClone(settings), ...more });
const apart = (more) => ({ ...home([]), settings: { ...structuredClone(settings), ...more } });

{ // The form with the command of an agent, after the test of it failed
  const w = open(true), form = { command: 'quill serve --acp', name: 'Quill', login: '~/.quill' };
  const test = { id: 'trial_1 unfit', title: 'Quill can’t be used with this command', answers: [{ value: 'end', label: 'Cancel' }, { value: 'change', label: 'Change the command' }] };
  const typed = () => all(w.root).filter((n) => n.nodeName === 'INPUT').map((n) => n.value);
  w.page.state(apart({ agents: { adds: true, login: true, changes: true, test, form } }));
  w.page.open({ page: 'agents' });
  w.acts();
  w.clock.now += 1000;
  w.click(w.button('Change the command'));
  assert.deepEqual(w.acts(), ['answer trial_1 unfit change']);
  w.page.state(apart({ agents: { adds: true, login: true, changes: true } }));
  assert.deepEqual(typed(), Object.values(form), 'what was typed is gone');
  w.clock.now += 1000;
  w.click(w.button('Test it'));
  w.page.state(apart({ agents: { test: { id: 'trial_2 testing', title: 'Testing Quill …', answers: [] } } }));
  w.page.state(apart({ agents: { adds: true, changes: true } }));
  assert.deepEqual(typed(), [], 'it was taken, so the list is there again');
  assert.ok(text(w.root).includes('Enabled Agents'));
}

{ // A command with more lines than any screen has
  const w = open(false);
  w.root.height = 100_474.5;
  w.page.state(home([]));
  assert.deepEqual(w.said.at(-1), { size: { w: 400, h: 100_000 } }, 'the window refuses more, and ends');
}
