// The page as it is, with presses in it while its state changes.
import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import { all, open, text } from './dom.mjs';

const { settings } = JSON.parse(readFileSync(new URL('products-state.json', import.meta.url), 'utf8'));
const agent = (id, more) => ({ id, name: id, doing: { text: 'Working' }, chat: true, ...more });
const home = (agents, more) => ({ name: 'sam-desktop', line: '', status: { text: 'Connected' }, products: [{ name: 'Shop', agents }], settings: structuredClone(settings), ...more });
const browser = (other) => ({ use: { id: 'browser', label: 'Use', value: 'on', values: [] }, preferred: { label: 'Preferred', value: 'other', values: [{ value: 'other', label: 'Other' }] }, about: [{ value: 'other', text: '' }], other });
const apart = (more) => ({ ...home([]), settings: { ...structuredClone(settings), ...more } });
/** The last button of each row in a list. */
const last = (w, name) => all(w.root).filter((n) => n.nodeType === 1 && n.className.split(' ').includes(name)).map((n) => all(n).filter((one) => one.nodeName === 'BUTTON').at(-1)).filter(Boolean);

{ // The list of agents
  const w = open(false), lost = agent('lost', { lost: true });
  w.page.state(home([lost, agent('one'), agent('two')]));
  w.page.open({});
  w.clock.now += 1000;
  w.click(last(w, 'line')[0]);
  w.clock.now += 40;
  w.page.state(home([agent('one'), agent('two')]));
  w.clock.now += 110;
  w.click(last(w, 'line')[0]);
  assert.deepEqual(w.acts(), ['seen lost'], 'a double click on OK stops the agent below');
  w.clock.now += 600;
  w.click(last(w, 'line')[0]);
  assert.deepEqual(w.acts(), ['stop one']);

  w.page.state(home([agent('two')])); // it ended just before the press
  w.click(last(w, 'line')[0]);
  assert.deepEqual(w.acts(), [], 'the press was meant for the one that ended');
  w.clock.now += 600;
  w.page.state(home([agent('two', { doing: { text: 'Waits for you to write' } })]));
  w.click(last(w, 'line')[0]);
  assert.deepEqual(w.acts(), ['stop two'], 'nothing moved, so the press counts');

  w.page.state(home([agent('two')], { needs: [agent('three')] })); // above it
  w.click(w.button('Stop two'));
  w.page.state(home([agent('two')], { trouble: { title: 'Logged out', text: '' } }));
  w.click(w.button('Stop two'));
  assert.deepEqual(w.acts(), []);
  w.click(w.button('two'.concat('Working')));
  assert.deepEqual(w.acts(), ['open-chat two'], 'what does no harm works at once');
}

{ // Terminals
  const w = open(false), terminals = (...ids) => home([], { terminals: ids.map((id) => ({ id, folder: id })) });
  w.page.state(terminals('a', 'b'));
  w.page.open({});
  w.click(w.button('Migrate'));
  w.clock.now += 1000;
  w.page.state(terminals('b'));
  w.click(w.button('Migrate the agent in b'));
  assert.deepEqual(w.acts(), []);
  w.clock.now += 600;
  w.click(w.button('Migrate the agent in b'));
  assert.deepEqual(w.acts(), ['migrate b']);
}

{ // Refused websites
  const w = open(true);
  w.page.state(apart({ refused: ['a.example', 'b.example'] }));
  w.page.open({});
  w.click(w.button('Refused websites'));
  w.clock.now += 1000;
  const first = () => w.button('Add a.example') ?? w.button('Add b.example');
  w.click(first());
  w.page.state(apart({ refused: ['b.example'] }));
  w.clock.now += 150;
  w.click(first());
  assert.deepEqual(w.acts(), ['add-site a.example'], 'a double click on Add allows two websites');
  w.clock.now += 600;
  w.click(first());
  assert.deepEqual(w.acts(), ['add-site b.example']);
}

{ // Found agents, and the approval of a product, whose two buttons are in the same place
  const w = open(true), kind = (id) => ({ id, name: id, doing: { text: '' } });
  w.page.state(apart({ agents: { changes: true, on: [kind('claude')], off: [kind('goose'), kind('devin')] } }));
  w.page.open({ page: 'agents' });
  w.acts();
  w.clock.now += 1000;
  w.click(w.button('Turn on devin'));
  w.page.state(apart({ agents: { changes: true, on: [kind('claude'), kind('devin')], off: [kind('goose')] } }));
  w.click(w.button('Turn on goose'));
  assert.deepEqual(w.acts(), ['turn-on devin']);
  const product = (allowed) => apart({ connections: [{ ...settings.connections[0], allowed, canAllow: true }] });
  w.page.state(product(true));
  w.click(w.button('Permissions'));
  w.clock.now += 1000;
  w.click(w.button('Revoke local approval'));
  w.page.state(product(false));
  w.click(w.button('Allow product use'));
  assert.deepEqual(w.acts(), ['allow-product cloudready no']);
}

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

{ // A question that comes up below what was pressed
  const w = open(true), product = (id) => ({ ...settings.connections[0], id, name: id, active: true });
  const deploy = { id: 'deploy', label: 'Deploy', value: 'ask', values: [{ value: 'ask', label: 'Ask' }, { value: 'never', label: 'Never' }] };
  const now = () => apart({
    folders: ['shop', 'ledger'].map((id) => ({ id, name: id, about: '' })), connections: [product('shop'), product('ledger')], groups: [{ name: 'Permissions', settings: [deploy] }],
    agents: { changes: true, on: [{ id: 'quill', name: 'Quill', added: true, doing: {} }], off: [{ id: 'reed', name: 'Reed', added: true, doing: {} }] },
  });
  const scrolled = () => w.root.querySelector('[key=sure]')?.scrolled;
  w.page.state(now());
  for (const [page, ...presses] of [['permissions', 'Deploy: Ask', 'Never'], ['folders', 'Disconnect ledger'], ['agents', 'Change Quill', 'Remove Quill'], ['agents', 'Remove Reed']]) {
    w.page.open({ page });
    w.acts();
    w.clock.now += 1000;
    for (const press of presses) w.click(w.button(press));
    assert.equal(scrolled(), 1, `${presses.at(-1)}: the question can be below what is seen`);
    w.page.state(now());
    assert.equal(scrolled(), 1, 'the page jumps back while the person scrolls');
    assert.deepEqual(w.acts(), [], 'nothing is done yet');
  }
}

{ // Where no other agent can be added
  const w = open(true), pr = 'Or submit a PR to add it.';
  w.page.state(apart({ agents: { changes: true, adds: true } }));
  w.page.open({ page: 'agents' });
  assert.ok(w.button(pr));
  w.page.state(apart({ agents: { changes: true, note: 'Other agents can’t run here.' } }));
  assert.ok(text(w.root).includes('Other agents can’t run here.') && !w.button(pr), 'an Or that belongs to nothing');
}

{ // What is for all products doesn't look as if it were for the last one
  const w = open(true), groups = ['Permissions', 'Sandbox'].map((name) => ({ name, settings: [] })), connections = [{ ...settings.connections[0], name: 'Shop', active: true }];
  const titles = () => all(w.root).filter((n) => n.nodeName === 'H2').map(text);
  w.page.state(apart({ groups, connections }));
  w.page.open({});
  assert.deepEqual(titles(), ['Shop', 'All products', 'Sandbox']);
  w.page.state(apart({ groups, connections: undefined }));
  assert.deepEqual(titles(), ['Sandbox'], 'the page has that name already');
}

{ // The text about another browser
  const w = open(true), saved = 'Firefox on port 9222';
  const typed = (other) => apart({ folders: [], browser: browser(other) });
  const area = () => all(w.root).find((n) => n.nodeName === 'TEXTAREA');
  w.page.state(typed(saved));
  w.page.open({ page: 'browser' });
  w.acts();
  area().change(`${saved} `);
  w.page.state(typed(saved));
  assert.equal(area().value, `${saved} `, 'the next word is glued to this one');
  area().change(`${saved} with a profile `);
  w.click(w.button('Save'));
  assert.deepEqual(w.acts(), [`set other-browser ${saved} with a profile`]);
  assert.ok(w.button('Save'));
  w.page.state(typed(`${saved} with a profile`));
  assert.ok(!w.button('Save'), 'it is saved');
}

{ // A change that couldn't be saved is said on each page
  const w = open(true), why = 'That couldn’t be saved: the disk is full.';
  w.page.state(apart({ wrong: why, browser: browser() }));
  w.page.open({});
  for (const page of ['General', 'Products', 'Agents', 'Permissions', 'Browser']) {
    w.click(w.button(page));
    assert.ok(text(w.root).includes(why), page);
  }
  w.page.state(apart({ browser: browser() }));
  assert.ok(!text(w.root).includes(why));
}
